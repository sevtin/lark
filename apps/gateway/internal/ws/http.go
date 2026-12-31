package ws

import (
	"math"
	"net/http"
	"strconv"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"lark/pkg/xhttp"
)

// upgradeRequest 是完成 HTTP 参数校验后的连接身份。
type upgradeRequest struct {
	userID   int64
	platform int32
}

func (h *Hub) handleUpgrade(c *gin.Context) {
	request, ok := h.parseUpgradeRequest(c)
	if !ok {
		return
	}

	// HTTP 升级本身也是受管任务。关闭流程会等待正在进行的握手结束。
	if !h.admitTask() {
		httpError(c, ERROR_CODE_WS_EXCEED_MAX_CONNECTIONS, ERROR_WS_EXCEED_MAX_CONNECTIONS)
		return
	}
	defer h.workerGroup.Done()
	if !h.reserveConnection() {
		httpError(c, ERROR_CODE_WS_EXCEED_MAX_CONNECTIONS, ERROR_WS_EXCEED_MAX_CONNECTIONS)
		return
	}
	reserved := true // 成功创建 Client 后，容量名额改由 Client.closeConnection 释放。
	defer func() {
		if reserved {
			h.releaseConnection()
		}
	}()
	conn, err := h.upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		// Upgrade 负责错误响应，且可能已接管连接。
		h.logger.Warn(err.Error())
		return
	}
	client := newClient(h, conn, request.userID, request.platform)
	client.connectionReserved = true
	reserved = false
	h.admitUpgradedClient(client)
}

func (h *Hub) parseUpgradeRequest(c *gin.Context) (upgradeRequest, bool) {
	request := upgradeRequest{userID: requestUserID(c)}
	if request.userID == 0 {
		httpError(c, ERROR_CODE_HTTP_UID_DOESNOT_EXIST, ERROR_HTTP_UID_DOESNOT_EXIST)
		return upgradeRequest{}, false
	}
	request.platform = requestPlatform(c)
	if request.platform == 0 {
		httpError(c, ERROR_CODE_HTTP_PLATFORM_DOESNOT_EXIST, ERROR_HTTP_PLATFORM_DOESNOT_EXIST)
		return upgradeRequest{}, false
	}
	return request, true
}

// admitUpgradedClient 把已升级的物理连接交给 Hub 管理，然后启动唯一写协程并排队注册。
// liveConnections 先于异步任务登记，保证停服能关闭尚未写入会话索引的连接。
func (h *Hub) admitUpgradedClient(client *Client) {
	h.lifecycleMu.Lock()
	if h.stopping.Load() {
		h.lifecycleMu.Unlock()
		client.closeConnection()
		return
	}
	h.liveConnections.Store(client, struct{}{})
	h.lifecycleMu.Unlock()
	client.startWriter()
	if !client.isOnline() {
		return
	}
	if !tryEnqueue(h, h.registerQueue, client) {
		client.closeConnection()
	}
}

func httpError(ctx *gin.Context, code int32, err string) {
	xhttp.WriteJSON(ctx, http.StatusOK, gin.H{"code": code, "msg": err})
}

// 认证上下文优先于查询参数，即使上下文值无效也不回退；仅未认证场景可使用查询参数。
func requestUserID(c *gin.Context) int64 {
	value, exists := c.Get(WS_KEY_UID)
	if !exists {
		value = c.Query(WS_KEY_UID)
	}
	switch value := value.(type) {
	case int64:
		return value
	case string:
		parsed, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return 0
		}
		return parsed
	default:
		return 0
	}
}

func requestPlatform(c *gin.Context) int32 {
	value, exists := c.Get(WS_KEY_PLATFORM)
	if !exists {
		value = c.Query(WS_KEY_PLATFORM)
	}
	switch value := value.(type) {
	case uint32:
		if value > math.MaxInt32 {
			return 0
		}
		return int32(value)
	case int32:
		return value
	case string:
		parsed, err := strconv.ParseInt(value, 10, 32)
		if err != nil {
			return 0
		}
		return int32(parsed)
	default:
		return 0
	}
}

// writeUpgradeError 统一写入握手失败响应，同时保留 WebSocket HTTP 状态、版本头和应用 JSON 错误码。
func writeUpgradeError(w http.ResponseWriter, _ *http.Request, status int, err error) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Sec-Websocket-Version", "13")
	w.WriteHeader(status)
	_ = sonic.ConfigDefault.NewEncoder(w).Encode(gin.H{"code": ERROR_CODE_HTTP_UPGRADER_FAILED, "msg": err.Error()})
}
