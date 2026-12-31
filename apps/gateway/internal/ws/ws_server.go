package ws

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"lark/pkg/common/xgin"
	"lark/pkg/common/xjwt"
	"lark/pkg/conf"
	"lark/pkg/middleware"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
)

type Server struct {
	hub        *Hub
	runOnce    sync.Once
	done       chan struct{}
	stopOnce   sync.Once
	httpServer *http.Server
}

func NewServer(config *conf.WsServer, callback MessageCallback, tokens *xjwt.WsTokenManager) *Server {
	return newServer(config, callback, middleware.WsAuth(tokens))
}

// NewServerWithoutAuth 用于隔离的负载测试，请求仍须提供 uid 和 platform 查询参数。
func NewServerWithoutAuth(config *conf.WsServer, callback MessageCallback) *Server {
	return newServer(config, callback, nil)
}

func newServer(config *conf.WsServer, callback MessageCallback, auth gin.HandlerFunc) *Server {
	if config == nil {
		config = new(conf.WsServer)
	}
	logger := zap.L().Named("gateway.ws").Sugar()
	engine := xgin.NewGinServer().Engine
	ws := &Server{hub: NewHub(config, callback), done: make(chan struct{})}
	ws.httpServer = &http.Server{
		Addr: net.JoinHostPort(config.IP, strconv.Itoa(config.Port)), Handler: engine,
		ReadHeaderTimeout: 5 * time.Second,
	}
	ws.hub.logger = logger
	if auth != nil {
		engine.Use(auth)
	}
	engine.Use(middleware.Cors())
	engine.GET("/ws", ws.hub.handleUpgrade)
	return ws
}

func (ws *Server) Run() {
	ws.runOnce.Do(func() {
		go ws.serveHTTP()
		go ws.watchSignals()
	})
}

// Serve 在宿主持有的监听器上提供长连接服务；宿主负责调用 Shutdown。
// Fx 宿主可先同步绑定端口，成功后再启动 MQ 消费。
func (ws *Server) Serve(listener net.Listener) error {
	ws.hub.Run()
	return ws.httpServer.Serve(listener)
}

func (ws *Server) serveHTTP() {
	listener, err := net.Listen("tcp", ws.httpServer.Addr)
	if err == nil {
		err = ws.Serve(listener)
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		ws.hub.logger.Error("websocket HTTP server failed: ", err)
		ws.shutdown()
	}
}

func (ws *Server) watchSignals() {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(signals)
	select {
	case <-ws.done:
		return
	case <-signals:
		ws.shutdown()
	}
}

// Shutdown 停止接纳连接、关闭已升级连接并等待工作协程退出，支持并发调用。
// 截止时间仅限制等待，不限制回调执行。
func (ws *Server) Shutdown(ctx context.Context) error {
	ws.stopOnce.Do(func() {
		ws.hub.beginShutdown()
		go func() {
			_ = ws.httpServer.Shutdown(context.Background())
			<-ws.hub.done
			close(ws.done)
		}()
	})
	select {
	case <-ws.done:
		return nil
	case <-ctx.Done():
		_ = ws.httpServer.Close()
		return ctx.Err()
	}
}

// Wait 等待 HTTP 关闭及所有受管 Hub 任务完成。
func (ws *Server) Wait() { <-ws.done }

func (ws *Server) SendMessage(userID int64, platform int32, message []byte) int32 {
	return ws.hub.SendMessage(userID, platform, message)
}

// SendToUser 向指定用户的平台 1～5 发送消息，返回在线平台数和成功入队的平台数。
func (ws *Server) SendToUser(userID int64, message []byte) (onlinePlatforms int, queuedPlatforms int) {
	return ws.hub.SendToUser(userID, message)
}

// SendToUsers 向多个目标用户的在线平台投递，共享同一不可变载荷并忽略重复 UID。
func (ws *Server) SendToUsers(ctx context.Context, userIDs []int64, message []byte) (onlinePlatforms int, queuedPlatforms int, err error) {
	return ws.hub.SendToUsers(ctx, userIDs, message)
}

// SendToMatching 向本机满足条件的在线用户各平台投递，共享同一载荷及预构建帧。
func (ws *Server) SendToMatching(ctx context.Context, matches func(userID int64) bool, message []byte) (onlinePlatforms int, queuedPlatforms int, err error) {
	return ws.hub.SendToMatching(ctx, matches, message)
}

func (ws *Server) OnlineConnections() int {
	return ws.hub.OnlineConnections()
}

func (ws *Server) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := ws.Shutdown(ctx); err != nil {
		ws.hub.logger.Error("websocket shutdown: ", err)
	}
}
