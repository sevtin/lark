package seqb

import "context"

// Status 描述发号游标和 MySQL 预留上界，不代表消息成功落库的进度。
type Status struct {
	Cursor             int64  `json:"cursor"`
	ReservedUpperBound int64  `json:"reserved_upper_bound"`
	CursorKnown        bool   `json:"cursor_known"` // false 时 Cursor 是 MySQL 预留上界，实际发号游标未知。
	Mode               string `json:"mode"`
}

// Status 查询诊断信息；缓存缺失时以 MySQL 预留上界作为游标，CursorKnown=false。
func (a *Allocator) Status(ctx context.Context, id string) (Status, error) {
	if err := a.ctx.Err(); err != nil {
		return Status{}, err
	}
	if err := validateID(id); err != nil {
		return Status{}, err
	}
	var r Range
	var known bool
	if a.cfg.Mode == ModeFast {
		var err error
		key, lock := a.keys(id)
		r, known, err = a.take(ctx, id, []string{key, lock}, 0)
		if err != nil {
			return Status{}, err
		}
	}
	high, err := a.store.watermark(ctx, id)
	if err != nil {
		return Status{}, err
	}
	s := Status{
		Cursor:             high,
		ReservedUpperBound: high,
		CursorKnown:        a.cfg.Mode == ModeStrict || known,
		Mode:               a.cfg.Mode,
	}
	if known {
		s.Cursor = r.End
	}
	return s, nil
}
