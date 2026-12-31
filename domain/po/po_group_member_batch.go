package po

const (
	// GroupMemberBatchPending 表示成员批次已受理，等待处理。
	GroupMemberBatchPending uint32 = iota
	// GroupMemberBatchCompleted 表示成员批次已处理并保存结果。
	GroupMemberBatchCompleted
	// GroupMemberBatchFailed 表示成员批次执行失败。
	GroupMemberBatchFailed
)

const (
	// GroupMemberBatchInitialInvite 表示创建群时提交的首批成员邀请。
	GroupMemberBatchInitialInvite uint32 = iota
	// GroupMemberBatchAdditionalInvite 表示创建群后追加的成员邀请。
	GroupMemberBatchAdditionalInvite
)

type GroupMemberBatch struct {
	// 批次ID，雪花ID
	BatchId uint64 `json:"batch_id,string" gorm:"column:batch_id;type:bigint unsigned;primaryKey;not null;index:idx_dispatch,priority:4;index:idx_group,priority:2;index:idx_task,priority:3"`
	// 目标群ID
	ConvId uint64 `json:"conv_id,string" gorm:"column:conv_id;type:bigint unsigned;not null;index:idx_group,priority:1;index:idx_task,priority:1"`
	// 受理邀请的操作者UID
	OperatorUid uint64 `json:"operator_uid,string" gorm:"column:operator_uid;type:bigint unsigned;not null"`
	// 0建群初始邀请 1追加邀请
	Operation uint32 `json:"operation" gorm:"column:operation;type:tinyint unsigned;not null;default:0"`
	// 受理时的成员版本；较新的退出或移除优先
	BaseMemberVer uint64 `json:"base_member_ver,string" gorm:"column:base_member_ver;type:bigint unsigned;not null;default:1"`
	// 请求任务ID；旧任务为0，同一请求的多个批次共享此ID
	TaskId uint64 `json:"task_id,string" gorm:"column:task_id;type:bigint unsigned;not null;default:0;index:idx_task,priority:2"`
	// 本批受邀UID的JSON数组，最多500人
	MemberUids string `json:"member_uids" gorm:"column:member_uids;type:json;not null"`
	// 已完成批次中跳过的UID；NULL:无人跳过，与其他成员同事务保存
	FailedMemberUids *string `json:"failed_member_uids" gorm:"column:failed_member_uids;type:json"`
	// 本批请求人数
	MemberCount uint32 `json:"member_count" gorm:"column:member_count;type:int unsigned;not null"`
	// 0待处理 1已完成（可含部分跳过） 2整批失败
	Status uint32 `json:"status" gorm:"column:status;type:tinyint unsigned;not null;default:0;index:idx_dispatch,priority:1"`
	// MQ确认时间；0待发布
	PublishedTs uint64 `json:"published_ts" gorm:"column:published_ts;type:bigint unsigned;not null;default:0;index:idx_dispatch,priority:2"`
	// 下次可发布时间，含发布租约，毫秒
	AvailableTs uint64 `json:"available_ts" gorm:"column:available_ts;type:bigint unsigned;not null;default:0;index:idx_dispatch,priority:3"`
	// 创建时间，毫秒
	CreatedTs uint64 `json:"created_ts" gorm:"column:created_ts;type:bigint unsigned;not null"`
	// 处理完成时间，毫秒
	CompletedTs uint64 `json:"completed_ts" gorm:"column:completed_ts;type:bigint unsigned;not null;default:0"`
}

func (GroupMemberBatch) TableName() string { return "group_member_batch" }
