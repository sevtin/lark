package query

import (
	"context"
	"fmt"
	"gorm.io/gorm"
	"lark/pkg/common/xmysql"
)

// WalletAudit是同一主库快照的诊断结果，不执行任何余额修正。
type WalletAudit struct {
	WalletAmount     string `json:"wallet_amount"`
	EnvelopeAmount   string `json:"envelope_amount"`
	TransferAmount   string `json:"transfer_amount"`
	Obligations      string `json:"total_amount"`
	InvalidWallets   int64  `json:"invalid_wallets"`
	InvalidEnvelopes int64  `json:"invalid_envelopes"`
	InvalidTransfers int64  `json:"invalid_transfers"`
	InvalidFlows     int64  `json:"invalid_flows"`
	PendingReturns   int64  `json:"pending_returns"`
	// OldestReturnTs为最早资金退回义务时间：过期时间或收款人主动退还时间。
	OldestReturnTs uint64 `json:"oldest_return_ts"`
	PendingOutbox  int64  `json:"pending_outbox"`
	PausedOutbox   int64  `json:"paused_outbox"`
	OldestOutboxTs uint64 `json:"oldest_outbox_ts"`
}

// ReadWalletAuditTx要求调用方显式开启REPEATABLE READ只读事务；查询顺序使用同一连接。
func ReadWalletAuditTx(ctx context.Context, tx *gorm.DB) (*WalletAudit, error) {
	if tx == nil {
		return nil, xmysql.ErrNoTransaction
	}
	now, err := xmysql.NowMillis(ctx, tx)
	if err != nil {
		return nil, fmt.Errorf("read wallet audit time: %w", err)
	}
	result := new(WalletAudit)
	checks := []struct {
		sql string
		out any
	}{
		{`SELECT COALESCE(SUM(CAST(balance AS DECIMAL(65,0))+frozen_amount),0) FROM wallet WHERE asset_type=1 AND currency='CNY'`, &result.WalletAmount},
		{`SELECT COALESCE(SUM(remaining_amount),0) FROM red_envelope`, &result.EnvelopeAmount},
		{`SELECT COALESCE(SUM(amount),0) FROM wallet_transfer WHERE transfer_status IN (1,3)`, &result.TransferAmount},
		{`SELECT (SELECT COALESCE(SUM(CAST(balance AS DECIMAL(65,0))+frozen_amount),0) FROM wallet WHERE asset_type=1 AND currency='CNY')+(SELECT COALESCE(SUM(remaining_amount),0) FROM red_envelope)+(SELECT COALESCE(SUM(amount),0) FROM wallet_transfer WHERE transfer_status IN (1,3))`, &result.Obligations},
		{`SELECT COUNT(*) FROM wallet w LEFT JOIN wallet_flow f ON f.wallet_id=w.wallet_id AND f.wallet_ver=w.ver WHERE CAST(w.balance AS DECIMAL(65,0))+w.frozen_amount>9223372036854775807 OR (w.ver>0 AND (f.flow_id IS NULL OR f.balance_after<>w.balance OR f.frozen_after<>w.frozen_amount))`, &result.InvalidWallets},
		{`SELECT COUNT(*) FROM red_envelope e LEFT JOIN (SELECT envelope_id,COUNT(*) AS n,SUM(amount) AS amount FROM red_envelope_claim GROUP BY envelope_id)c ON c.envelope_id=e.envelope_id LEFT JOIN (SELECT envelope_id,COUNT(*) AS n,SUM(amount) AS amount FROM red_envelope_share GROUP BY envelope_id)s ON s.envelope_id=e.envelope_id WHERE e.status IN (1,2,3,4) AND (COALESCE(c.amount,0)+e.remaining_amount+e.refunded_amount<>e.total_amount OR COALESCE(c.n,0)+e.remaining_count+e.refunded_count<>e.total_count OR COALESCE(s.amount,0)<>e.total_amount OR COALESCE(s.n,0)<>e.total_count OR (e.status=2 AND (e.remaining_amount<>0 OR e.refunded_amount<>0)) OR (e.status=4 AND (e.remaining_amount<>0 OR e.remaining_count<>0)))`, &result.InvalidEnvelopes},
		{`SELECT COUNT(*) FROM wallet_transfer WHERE amount=0 OR (transfer_status=1 AND (received_ts<>0 OR refunded_ts<>0 OR refund_type<>0)) OR (transfer_status=2 AND (received_ts=0 OR receiver_wallet_id=0 OR refunded_ts<>0 OR refund_type<>0)) OR (transfer_status=3 AND (refund_type NOT IN (1,2) OR refund_requested_ts=0 OR received_ts<>0 OR refunded_ts<>0)) OR (transfer_status=4 AND (refund_type NOT IN (1,2) OR refund_requested_ts=0 OR refunded_ts=0 OR received_ts<>0))`, &result.InvalidTransfers},
		{`SELECT COUNT(*) FROM wallet_flow WHERE CAST(balance_after AS DECIMAL(65,0))-balance_before<>balance_delta OR CAST(frozen_after AS DECIMAL(65,0))-frozen_before<>frozen_delta`, &result.InvalidFlows},
		{`SELECT COUNT(*) FROM wallet_outbox WHERE delivery_status=0`, &result.PendingOutbox},
		{`SELECT COUNT(*) FROM wallet_outbox WHERE delivery_status=2`, &result.PausedOutbox},
		{`SELECT COALESCE(MIN(created_ts),0) FROM wallet_outbox WHERE delivery_status=0`, &result.OldestOutboxTs},
	}
	for index, check := range checks {
		if err := tx.WithContext(ctx).Raw(check.sql).Scan(check.out).Error; err != nil {
			return nil, fmt.Errorf("wallet audit query %d: %w", index, err)
		}
	}
	// 包含已到期但尚未被监听/扫描受理的原单，避免遗漏真正的补偿积压。
	pending := `SELECT (SELECT COUNT(*) FROM wallet_transfer WHERE transfer_status=3 OR (transfer_status=1 AND expires_ts<=?))+
        (SELECT COUNT(*) FROM red_envelope WHERE status=3 OR (status=1 AND expires_ts<=?))`
	if err := tx.WithContext(ctx).Raw(pending, now, now).Scan(&result.PendingReturns).Error; err != nil {
		return nil, fmt.Errorf("count pending wallet returns: %w", err)
	}
	oldest := `SELECT COALESCE(MIN(t.due_ts),0) FROM (
        SELECT CASE WHEN transfer_status=3 AND refund_type=1 THEN refund_requested_ts ELSE expires_ts END AS due_ts
        FROM wallet_transfer WHERE transfer_status=3 OR (transfer_status=1 AND expires_ts<=?)
        UNION ALL SELECT expires_ts AS due_ts FROM red_envelope WHERE status=3 OR (status=1 AND expires_ts<=?)
    )t`
	if err := tx.WithContext(ctx).Raw(oldest, now, now).Scan(&result.OldestReturnTs).Error; err != nil {
		return nil, fmt.Errorf("read oldest wallet return obligation: %w", err)
	}
	return result, nil
}
