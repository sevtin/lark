package po

import "time"

type JobRunStatus uint8

const (
	JobRunPending JobRunStatus = iota // 未开始
	JobRunRunning                     // 运行中
	JobRunSuccess                     // 成功
	JobRunFailed                      // 失败
	JobRunKilled                      // 停服取消
)

// JobRecord 保存定时任务每次执行的记录，不表示分布式任务锁。
type JobRecord struct {
	ID         int64        `gorm:"column:id;type:bigint unsigned;primaryKey;autoIncrement;not null" json:"id,string"`                                                    // 自增记录ID
	CronExpr   string       `gorm:"column:cron_expr;type:varchar(64);not null;default:''" json:"cron_expr"`                                                               // 含秒字段的Cron表达式
	JobName    string       `gorm:"column:job_name;type:varchar(60);not null;default:'';index:idx_name_started,priority:1" json:"job_name"`                               // 任务名称
	Args       string       `gorm:"column:args;type:varchar(255);not null;default:''" json:"args"`                                                                        // 命令行任务参数
	StartedAt  *time.Time   `gorm:"column:started_at;type:datetime;default:null;index:idx_name_started,priority:2;index:idx_status_started,priority:2" json:"started_at"` // 开始时间，NULL表示未开始
	FinishedAt *time.Time   `gorm:"column:finished_at;type:datetime;default:null" json:"finished_at"`                                                                     // 结束时间，NULL表示未结束
	ExecStatus JobRunStatus `gorm:"column:exec_status;type:tinyint unsigned;not null;default:0;index:idx_status_started,priority:1" json:"exec_status"`                   // 运行状态，0至4对应上述枚举
	ResultMsg  string       `gorm:"column:result_msg;type:varchar(512);not null;default:''" json:"result_msg"`                                                            // 执行结果说明
	CreatedTs  int64        `gorm:"column:created_ts;type:bigint unsigned;not null;default:0" json:"created_ts"`                                                          // 创建时间，Unix毫秒
	UpdatedTs  int64        `gorm:"column:updated_ts;type:bigint unsigned;not null;default:0" json:"updated_ts"`                                                          // 更新时间，Unix毫秒
	DeletedTs  int64        `gorm:"column:deleted_ts;type:bigint unsigned;not null;default:0" json:"deleted_ts"`                                                          // 删除时间，Unix毫秒；0表示未删除
}

func (JobRecord) TableName() string { return "job_records" }
