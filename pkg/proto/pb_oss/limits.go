package pb_oss

const (
	MaxFileBytes   = 20 << 20
	MaxImageBytes  = 10 << 20
	MaxAvatarBytes = 5 << 20
	// 预留protobuf元数据空间和multipart边界空间。
	MaxRPCBytes     = MaxFileBytes + (64 << 10)
	MaxRequestBytes = MaxFileBytes + (1 << 20)
)
