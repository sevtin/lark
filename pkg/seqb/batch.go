package seqb

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// MaxBatchKeys 限制一次严格模式事务涉及的会话数。
const MaxBatchKeys = 500

// BatchResult 区分可使用号码与单个会话的失败；整次SQL或提交失败由方法error返回。
type BatchResult struct {
	Values   map[string]int64
	Failures map[string]error
}

// NextBatchAfter 在严格模式中为每个会话独立分配一个大于对应floor的号码。
// 可用号码独立提交，单会话耗尽仅记录Failures；整次提交结果未知时号码不可回收。
// 不会把不同会话当成同一连续号段。
func (a *Allocator) NextBatchAfter(ctx context.Context, floors map[string]int64) (*BatchResult, error) {
	if a.cfg.Mode != ModeStrict {
		return nil, errors.New("batch sequence allocation requires strict mode")
	}
	if err := a.ctx.Err(); err != nil {
		return nil, err
	}
	ids, failures, err := batchKeys(floors)
	if err != nil {
		return nil, err
	}
	result := &BatchResult{Values: make(map[string]int64, len(ids)), Failures: failures}
	if len(ids) == 0 {
		return result, nil
	}
	err = transaction(ctx, a.store.db, func(tx *gorm.DB) error {
		values := make([]string, len(ids))
		args := make([]any, 0, len(ids)*2)
		for i, id := range ids {
			values[i] = "(?,?,0)"
			args = append(args, a.store.namespace, id)
		}
		if err := tx.Exec("INSERT INTO seq_counters(namespace,conv_id,high_watermark) VALUES "+strings.Join(values, ",")+" ON DUPLICATE KEY UPDATE namespace=namespace", args...).Error; err != nil {
			return fmt.Errorf("ensure batch counters: %w", err)
		}
		var rows []struct {
			ConvID string `gorm:"column:conv_id"`
			High   int64  `gorm:"column:high_watermark"`
		}
		if err := tx.Raw("SELECT conv_id,high_watermark FROM seq_counters WHERE namespace=? AND conv_id IN ? ORDER BY conv_id FOR UPDATE", a.store.namespace, ids).Scan(&rows).Error; err != nil {
			return fmt.Errorf("lock batch counters: %w", err)
		}
		if len(rows) != len(ids) {
			return fmt.Errorf("batch sequence counters missing")
		}
		cases := make([]string, 0, len(rows))
		args = args[:0]
		for _, row := range rows {
			base := max(row.High, floors[row.ConvID])
			if base >= MaxSeq {
				result.Failures[row.ConvID] = ErrExhausted
				continue
			}
			result.Values[row.ConvID] = base + 1
			cases = append(cases, "WHEN ? THEN ?")
			args = append(args, row.ConvID, base+1)
		}
		if len(cases) == 0 {
			return nil
		}
		allocatedIDs := make([]string, 0, len(result.Values))
		for _, id := range ids {
			if _, ok := result.Values[id]; ok {
				allocatedIDs = append(allocatedIDs, id)
			}
		}
		args = append(args, a.store.namespace, allocatedIDs)
		if err := tx.Exec("UPDATE seq_counters SET high_watermark=CASE conv_id "+strings.Join(cases, " ")+" END,updated_at=CURRENT_TIMESTAMP(6) WHERE namespace=? AND conv_id IN ?", args...).Error; err != nil {
			return fmt.Errorf("advance batch counters: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}
func batchKeys(floors map[string]int64) ([]string, map[string]error, error) {
	if len(floors) > MaxBatchKeys {
		return nil, nil, fmt.Errorf("sequence batch exceeds %d keys", MaxBatchKeys)
	}
	ids := make([]string, 0, len(floors))
	failures := make(map[string]error)
	for id, floor := range floors {
		if err := validateID(id); err != nil {
			failures[id] = err
			continue
		}
		if floor < 0 {
			failures[id] = errors.New("floor must not be negative")
			continue
		}
		if floor >= MaxSeq {
			failures[id] = ErrExhausted
			continue
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		left, _ := strconv.ParseUint(ids[i], 10, 64)
		right, _ := strconv.ParseUint(ids[j], 10, 64)
		return left < right
	})
	return ids, failures, nil
}
