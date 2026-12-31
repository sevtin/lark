package ws

import (
	"time"
)

const (
	// 向对端写入消息的超时时间。
	WS_WRITE_WAIT = 3 * time.Second
	// 等待对端下一条 pong 消息的超时时间。
	WS_PONG_WAIT = 90 * time.Second
	// 向对端发送 ping 的间隔，必须小于 pongTimeout。
	WS_PING_PERIOD = 30 * time.Second
	// 允许接收的最大消息大小，单位为字节。
	WS_READ_MAX_MESSAGE_BUFFER_SIZE = 64 * 1024
	// 每个连接使用小队列，减少空闲连接的底层数组开销，避免慢客户端在断开前积压过多过时数据。
	WS_WRITE_MAX_MESSAGE_CHAN_SIZE = 32
	// WS_WRITE_BATCH_SIZE 是一次从连接发送队列收集的最大消息数。
	WS_WRITE_BATCH_SIZE = 16
	// WS_READ_BUFFER_SIZE 是升级器默认读取缓冲区大小，单位为字节。
	WS_READ_BUFFER_SIZE = 4096
	// WS_WRITE_BUFFER_SIZE 是升级器默认写入缓冲区大小，单位为字节。
	WS_WRITE_BUFFER_SIZE = 1024
	// WS_CHAN_SERVER_READ_MESSAGE_SIZE 是服务端接收客户端消息队列的默认容量。
	WS_CHAN_SERVER_READ_MESSAGE_SIZE = 10000
	// WS_DEFAULT_MAX_CONNECTIONS 是进程允许同时保持的默认 WebSocket 连接数上限。
	WS_DEFAULT_MAX_CONNECTIONS = 500000
	// WS_MIN_CONSUMER_SIZE 是入站消息处理工作协程的最小数量。
	WS_MIN_CONSUMER_SIZE = 16
	// WS_MAX_CONSUMER_SIZE 是入站消息处理工作协程的最大数量。
	WS_MAX_CONSUMER_SIZE = 256
	// WS_CONSUMERS_PER_CPU 是每个逻辑处理器对应的入站消息处理工作协程数。
	WS_CONSUMERS_PER_CPU = 4
	// WS_MIN_LIFECYCLE_WORKER_SIZE 是连接生命周期工作协程的最小数量。
	WS_MIN_LIFECYCLE_WORKER_SIZE = 8
	// WS_MAX_LIFECYCLE_WORKER_SIZE 是连接生命周期工作协程的最大数量。
	WS_MAX_LIFECYCLE_WORKER_SIZE = 64
	// WS_LIFECYCLE_WORKERS_PER_CPU 是每个逻辑处理器对应的连接生命周期工作协程数。
	WS_LIFECYCLE_WORKERS_PER_CPU = 2
	// WS_HEARTBEAT_TICK 是心跳调度器检查到期任务的周期。
	WS_HEARTBEAT_TICK = time.Second
	// WS_REGISTRY_SHARDS 是本地在线连接表的分片数。
	WS_REGISTRY_SHARDS = 256
)

var (
	WS_MSG_BUF_PING  = []byte("PING")
	WS_MSG_BUF_PONG  = []byte("PONG")
	WS_MSG_BUF_CLOSE = []byte("CLOSE")
)

const (
	// WS_KEY_UID 是握手身份中保存用户 UID 的键。
	WS_KEY_UID = "uid"
	// WS_KEY_PLATFORM 是握手身份中保存客户端平台的键。
	WS_KEY_PLATFORM = "platform"
)

const (
	// ERROR_CODE_HTTP_UPGRADER_FAILED 表示 HTTP 请求无法升级为 WebSocket。
	ERROR_CODE_HTTP_UPGRADER_FAILED = 3001
	// ERROR_CODE_HTTP_UID_DOESNOT_EXIST 表示握手身份缺少用户 UID。
	ERROR_CODE_HTTP_UID_DOESNOT_EXIST = 3002
	// ERROR_CODE_HTTP_PLATFORM_DOESNOT_EXIST 表示握手身份缺少平台。
	ERROR_CODE_HTTP_PLATFORM_DOESNOT_EXIST = 3003
)
const (
	// ERROR_HTTP_UID_DOESNOT_EXIST 是握手缺少 UID 时使用的错误描述。
	ERROR_HTTP_UID_DOESNOT_EXIST = "uid 缺失"
	// ERROR_HTTP_PLATFORM_DOESNOT_EXIST 是握手缺少平台时使用的错误描述。
	ERROR_HTTP_PLATFORM_DOESNOT_EXIST = "platform 缺失"
)

const (
	// WS_SEND_MSG_SUCCESS 表示发送时存在可用连接。
	WS_SEND_MSG_SUCCESS = 0
	// WS_CLIENT_OFFLINE 表示找不到可投递的在线连接。
	WS_CLIENT_OFFLINE = 3021
)

const (
	// ERROR_CODE_WS_EXCEED_MAX_CONNECTIONS 表示 WebSocket 连接已达到容量上限。
	ERROR_CODE_WS_EXCEED_MAX_CONNECTIONS = 3031
)
const (
	// ERROR_WS_EXCEED_MAX_CONNECTIONS 是 WebSocket 达到容量上限时使用的错误描述。
	ERROR_WS_EXCEED_MAX_CONNECTIONS = "超出最大连接数限制"
)
