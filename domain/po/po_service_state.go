package po

type ServiceState struct {
	// 数据代次记录固定使用主键 1。
	ID uint8 `json:"id" gorm:"column:id;type:tinyint unsigned;primaryKey;autoIncrement:false;not null"`
	// 会话库与消息库共用的数据代次，协调初始化时更新。
	Epoch string `json:"epoch" gorm:"column:epoch;type:varchar(64);not null"`
	// 当前数据库结构版本。
	SchemaVer uint32 `json:"schema_ver" gorm:"column:schema_ver;type:int unsigned;not null;default:17"`
}

func (ServiceState) TableName() string { return "service_state" }
