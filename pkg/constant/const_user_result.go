package constant

// 用户业务错误码，供用户 RPC 响应和 HTTP 客户端共同使用。
const (
	USER_RESULT_UNAUTHORIZED      int32 = 401  // 身份凭证无效、登录会话失效或密码校验失败
	USER_RESULT_FORBIDDEN         int32 = 1403 // 不允许查看其他用户的本人私有详情
	USER_RESULT_NOT_FOUND         int32 = 1404 // 用户、用户配置或登录设备不存在
	USER_RESULT_CONFLICT          int32 = 1409 // 手机号已注册或账户 ID 已被占用
	USER_RESULT_TOO_MANY_REQUESTS int32 = 1429 // 请求过于频繁，触发验证码或登录限流
	USER_RESULT_INVALID_ARGUMENT  int32 = 1702 // 请求参数不合法，或验证码无效、已过期
)
