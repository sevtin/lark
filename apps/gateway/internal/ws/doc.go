// Package ws 提供 WebSocket 长连接接入、会话管理和定向异步消息投递。
//
// Server 管理 HTTP 服务、认证和停服；Hub 组合会话注册、心跳与入站分发组件。
// ClientKey 使用用户 ID 和平台定位连接，同一身份的新连接替换旧连接。
// Client 管理单个连接的读取、有界发送队列、唯一写协程和关闭流程。
// Stream 保留通用 method/data 消息格式，业务消息交给 MessageCallback 处理。
//
// 注册表锁内只更新内存状态，网络 I/O 和应用回调在锁外执行。
// 所有连接关闭入口汇合到 closeConnection，停服先停止接纳再等待受管任务退出。
package ws
