package router

import (
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"

	"lark/pkg/common/xgin"
	"lark/pkg/common/xjwt"
	"lark/pkg/common/xredis"
	"lark/pkg/middleware"
)

// Groups is constructed once per application, before business routes register.
type Groups struct {
	Open    *gin.RouterGroup
	Private *gin.RouterGroup
}

// Module assembles route registration without adding business dependencies to server.
var Module = fx.Module("http-routes",
	fx.Provide(newGroups),
	userRoutes,
	msgRoutes,
	ossRoutes,
	historyRoutes,
	conversationRoutes,
	friendRoutes,
	groupRoutes,
	walletRoutes,
	redRoutes,
)

func newGroups(server *xgin.GinServer, redisClient *xredis.Client, tokens *xjwt.TokenManager) *Groups {
	return &Groups{
		Open:    server.Engine.Group("open"),
		Private: server.Engine.Group("api", middleware.JwtAuth(redisClient, tokens)),
	}
}
