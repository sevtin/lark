package query

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"lark/pkg/common/xmysql"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_history"
)

// 列表读取存储基线；公共撤回后已抵扣的基线在下次已读推进时重新计算。
const messageVersionColumns = `
SELECT s.epoch,h.conv_id,h.msg_seq,h.event_seq,h.total_msg_count,
       r.uid,r.read_seq,r.state_ver,r.has_deletes,r.msg_count`
const previewColumns = `,
 h.preview_msg_seq,h.preview_visible_from_seq,h.preview_srv_ts,
 r.preview_msg_seq AS personal_seq,r.preview_visible_from_seq AS personal_origin,r.preview_srv_ts AS personal_ts`
const messagePositionTables = `
FROM service_state s
LEFT JOIN message_commit_head h ON h.conv_id IN ?
LEFT JOIN message_read_state r ON r.conv_id=h.conv_id AND r.uid=?
WHERE s.id=1`

type messagePosition struct {
	Epoch                                              string
	ConvId                                             *uint64
	MsgSeq, EventSeq                                   uint64
	TotalMsgCount                                      int64
	Uid, ReadSeq, StateVer                             uint64
	HasDeletes                                         bool
	PreviewMsgSeq, PreviewVisibleFromSeq, PreviewSrvTs uint64
	PersonalSeq, PersonalOrigin, PersonalTs            uint64
	MsgCount                                           int64
}

func (q *messageCountQuery) Positions(ctx context.Context, uid uint64, convIDs []uint64, versionsOnly bool) (*pb.MessageSourcesData, error) {
	data := new(pb.MessageSourcesData)
	if len(convIDs) == 0 {
		return data, nil
	}
	columns := messageVersionColumns
	if !versionsOnly {
		columns += previewColumns
	}
	var rows []messagePosition
	started := time.Now()
	queryErr := xmysql.UsePrimary(q.db).WithContext(ctx).Raw(columns+messagePositionTables, convIDs, uid).Scan(&rows).Error
	if slog.Default().Enabled(ctx, slog.LevelDebug) {
		pool, poolErr := q.db.DB()
		if poolErr == nil {
			stats := pool.Stats()
			slog.DebugContext(ctx, "message sources query", "ids", len(convIDs),
				"versions_only", versionsOnly, "duration", time.Since(started), "failed", queryErr != nil,
				"open", stats.OpenConnections, "in_use", stats.InUse, "idle", stats.Idle,
				"wait_count", stats.WaitCount, "wait_duration", stats.WaitDuration,
				"max_idle_closed", stats.MaxIdleClosed, "max_idle_time_closed", stats.MaxIdleTimeClosed)
		}
	}
	if queryErr != nil {
		return nil, fmt.Errorf("read message positions: %w", queryErr)
	}
	// 即使本批没有提交头，仍应返回数据代次。缺失单例行属于初始化错误。
	if len(rows) == 0 || rows[0].Epoch == "" {
		return nil, fmt.Errorf("message service epoch is uninitialized")
	}
	data.Epoch = rows[0].Epoch
	if !versionsOnly {
		data.Pointers = make([]*dto.SummaryPointer, 0, len(rows))
	}
	data.Heads = make([]*dto.CommitPosition, 0, len(rows))
	data.Reads = make([]*dto.ReadPosition, 0, len(rows))
	for _, row := range rows {
		if row.ConvId == nil {
			continue
		}
		data.Heads = append(data.Heads, &dto.CommitPosition{
			ConvId:        *row.ConvId,
			MsgSeq:        row.MsgSeq,
			EventSeq:      row.EventSeq,
			TotalMsgCount: row.TotalMsgCount,
		})
		if row.PreviewMsgSeq != 0 {
			data.Pointers = append(data.Pointers, &dto.SummaryPointer{
				ConvId: *row.ConvId, MsgSeq: row.PreviewMsgSeq, VisibleFromSeq: row.PreviewVisibleFromSeq, SrvTs: row.PreviewSrvTs,
			})
		}
		if row.PersonalSeq != 0 {
			data.Pointers = append(data.Pointers, &dto.SummaryPointer{
				ConvId: *row.ConvId, AudienceUid: row.Uid, MsgSeq: row.PersonalSeq, VisibleFromSeq: row.PersonalOrigin, SrvTs: row.PersonalTs,
			})
		}
		if row.Uid != 0 {
			data.Reads = append(data.Reads, &dto.ReadPosition{
				ConvId:     *row.ConvId,
				ReadSeq:    row.ReadSeq,
				StateVer:   row.StateVer,
				MsgCount:   row.MsgCount,
				HasDeletes: row.HasDeletes,
			})
		}
	}
	return data, nil
}
