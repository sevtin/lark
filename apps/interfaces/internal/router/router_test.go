package router_test

import (
	"context"
	"lark/apps/interfaces/internal/ctrl/ctrl_red"
	"lark/apps/interfaces/internal/ctrl/ctrl_wallet"
	red_client "lark/apps/red/client"
	wallet_client "lark/apps/wallet/client"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin"
	"go.uber.org/fx"
	"google.golang.org/grpc"

	conversation_client "lark/apps/conversation/client"
	friend_client "lark/apps/friend/client"
	group_client "lark/apps/group/client"
	history_client "lark/apps/history/client"
	"lark/apps/interfaces/internal/config"
	"lark/apps/interfaces/internal/ctrl/ctrl_conversation"
	"lark/apps/interfaces/internal/ctrl/ctrl_friend"
	"lark/apps/interfaces/internal/ctrl/ctrl_group"
	"lark/apps/interfaces/internal/ctrl/ctrl_history"
	"lark/apps/interfaces/internal/ctrl/ctrl_msg"
	"lark/apps/interfaces/internal/ctrl/ctrl_oss"
	"lark/apps/interfaces/internal/ctrl/ctrl_user"
	"lark/apps/interfaces/internal/router"
	"lark/apps/interfaces/internal/server"
	msg_client "lark/apps/msg/client"
	oss_client "lark/apps/oss/client"
	user_client "lark/apps/user/client"
	"lark/pkg/common/xgin"
	"lark/pkg/common/xjwt"
	"lark/pkg/common/xredis"
	pb "lark/pkg/proto/pb_user"
)

type unusedWalletClient struct{ wallet_client.WalletClient }
type unusedRedClient struct{ red_client.RedClient }

type unusedConversationClient struct {
	conversation_client.ConversationClient
}
type unusedHistoryClient struct{ history_client.HistoryClient }

type unusedUserClient struct{ user_client.UserClient }

func (unusedUserClient) AppConfig(context.Context, *pb.AppConfigReq, ...grpc.CallOption) (*pb.AppConfigResp, error) {
	return &pb.AppConfigResp{Data: &pb.AppConfigData{ApiUrl: "https://api.test", ResourceUrl: "https://cdn.test/files"}}, nil
}

type unusedFriendClient struct{ friend_client.FriendClient }

type unusedGroupClient struct{ group_client.GroupClient }

type unusedOSSClient struct{ oss_client.OSSClient }

type unusedMsgClient struct{ msg_client.MsgClient }

func TestRouteModuleHasNoDependencyCycleAndPreservesAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var httpServer *xgin.GinServer
	app := fx.New(
		fx.NopLogger,
		fx.Supply(&config.Config{}, &xredis.Client{}, &xjwt.TokenManager{}),
		fx.Provide(
			func() wallet_client.WalletClient { return unusedWalletClient{} }, ctrl_wallet.NewWalletCtrl,
			func() red_client.RedClient { return unusedRedClient{} }, ctrl_red.NewRedCtrl,
			func() oss_client.OSSClient { return unusedOSSClient{} },
			ctrl_oss.NewOSSCtrl,
			func() history_client.HistoryClient { return unusedHistoryClient{} },
			ctrl_history.NewHistoryCtrl,
			func() conversation_client.ConversationClient { return unusedConversationClient{} },
			ctrl_conversation.NewConversationCtrl,
			func() user_client.UserClient { return unusedUserClient{} },
			func() msg_client.MsgClient { return unusedMsgClient{} },
			func() friend_client.FriendClient { return unusedFriendClient{} },
			ctrl_friend.NewFriendCtrl, func() group_client.GroupClient { return unusedGroupClient{} },
			ctrl_group.NewGroupCtrl, ctrl_user.NewUserCtrl, ctrl_msg.NewMsgCtrl, server.NewServer,
		),
		router.Module,
		fx.Invoke(server.RegisterLifecycle),
		fx.Populate(&httpServer),
	)
	if err := app.Err(); err != nil {
		t.Fatalf("Fx route assembly failed: %v", err)
	}
	expected := map[string]string{
		"/api/oss/upload_file":           http.MethodPost,
		"/api/oss/upload_image":          http.MethodPost,
		"/api/oss/upload_avatar":         http.MethodPost,
		"/api/oss/resolve":               http.MethodGet,
		"/api/conversation/clear":        http.MethodPost,
		"/api/conversation/unread_count": http.MethodGet,
		"/api/conversation/mark_unread":  http.MethodPost,
		"/api/conversation/unmute":       http.MethodPost,
		"/api/conversation/mute":         http.MethodPost,
		"/api/conversation/unpin":        http.MethodPost,
		"/api/conversation/pin":          http.MethodPost,
		"/api/conversation/list":         http.MethodPost,
		"/api/conversation/details":      http.MethodPost,
		"/api/conversation/sync":         http.MethodGet,
		"/api/group/member_task_status":  http.MethodGet,
		"/api/history/list":              http.MethodGet,
		"/api/history/pinned_list":       http.MethodGet,
		"/api/history/reader_list":       http.MethodGet,
		"/api/group/create":              http.MethodPost,
		"/api/group/update":              http.MethodPost,
		"/api/group/card":                http.MethodGet,
		"/api/group/detail":              http.MethodGet,
		"/api/group/list":                http.MethodGet,
		"/api/group/search":              http.MethodGet,
		"/api/group/send_request":        http.MethodPost,
		"/api/group/request_list":        http.MethodGet,
		"/api/group/accept_request":      http.MethodPost,
		"/api/group/reject_request":      http.MethodPost,
		"/api/group/add_member":          http.MethodPost,
		"/api/group/remove_member":       http.MethodPost,
		"/api/group/member_list":         http.MethodGet,
		"/api/group/member_search":       http.MethodGet,
		"/api/group/member_detail":       http.MethodGet,
		"/api/group/self_detail":         http.MethodGet,
		"/api/group/update_nickname":     http.MethodPost,
		"/api/group/add_admin":           http.MethodPost,
		"/api/group/remove_admin":        http.MethodPost,
		"/api/group/transfer_ownership":  http.MethodPost,
		"/api/group/mute_member":         http.MethodPost,
		"/api/group/unmute_member":       http.MethodPost,
		"/api/group/mute_all":            http.MethodPost,
		"/api/group/unmute_all":          http.MethodPost,
		"/api/group/notice":              http.MethodGet,
		"/api/group/update_notice":       http.MethodPost,
		"/api/group/config":              http.MethodGet,
		"/api/group/update_config":       http.MethodPost,
		"/api/group/leave":               http.MethodPost,
		"/api/group/dissolve":            http.MethodPost,
		"/api/friend/open_conversation":  http.MethodPost,
		"/api/friend/send_request":       http.MethodPost,
		"/api/friend/request_list":       http.MethodGet,
		"/api/friend/accept_request":     http.MethodPost,
		"/api/friend/reject_request":     http.MethodPost,
		"/api/friend/delete":             http.MethodPost,
		"/api/friend/list":               http.MethodGet,
		"/api/friend/detail":             http.MethodGet,
		"/api/friend/update_remark":      http.MethodPost,
		"/api/friend/relation":           http.MethodGet,
		"/api/friend/block":              http.MethodPost,
		"/api/friend/unblock":            http.MethodPost,
		"/api/friend/blocked_list":       http.MethodGet,
		"/api/msg/send":                  http.MethodPost,
		"/api/msg/mark_read":             http.MethodPost,
		"/api/msg/recall":                http.MethodPost,
		"/api/msg/update":                http.MethodPost,
		"/api/msg/delete":                http.MethodPost,
		"/api/msg/pin":                   http.MethodPost,
		"/api/msg/unpin":                 http.MethodPost,
		"/api/msg/forward":               http.MethodPost,
		"/api/user/issue_ws_token":       http.MethodPost,
		"/api/user/sign_out":             http.MethodPost,
	}
	routes := map[string]string{}
	for _, route := range httpServer.Engine.Routes() {
		routes[route.Method+" "+route.Path] = route.Method
	}
	for _, path := range []string{"/api/msg/reader_list", "/api/msg/pinned_list", "/api/conversation/list", "/api/group/create_status"} {
		if _, exists := routes[http.MethodGet+" "+path]; exists {
			t.Fatalf("removed query route remains registered: %s", path)
		}
	}
	for path, method := range expected {
		if routes[method+" "+path] != method {
			t.Fatalf("route missing or method changed: %s", path)
		}
		request := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		httpServer.Engine.ServeHTTP(response, request)
		var result struct {
			Code int32 `json:"code"`
		}
		if err := sonic.Unmarshal(response.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if result.Code != 401 {
			t.Fatalf("private route %s bypassed JWT: %s", path, response.Body.String())
		}
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/open/user/sign_up", strings.NewReader(`{}`))
	request.Header.Set("Content-Type", "application/json")
	httpServer.Engine.ServeHTTP(response, request)
	var result struct {
		Code int32 `json:"code"`
	}
	if err := sonic.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Code == 401 || result.Code == 0 {
		t.Fatalf("open route should reach parameter validation: %s", response.Body.String())
	}
	public := httptest.NewRecorder()
	httpServer.Engine.ServeHTTP(public, httptest.NewRequest(http.MethodGet, "/open/user/app_config", nil))
	var configResult struct {
		Code int32             `json:"code"`
		Data map[string]string `json:"data"`
	}
	if err := sonic.Unmarshal(public.Body.Bytes(), &configResult); err != nil || public.Code != http.StatusOK || configResult.Code != 0 || len(configResult.Data) != 2 || configResult.Data["api_url"] != "https://api.test" || configResult.Data["resource_url"] != "https://cdn.test/files" || public.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected public config: %s %v", public.Body.String(), err)
	}
	health := httptest.NewRecorder()
	httpServer.Engine.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != http.StatusOK {
		t.Fatalf("health check changed: %d", health.Code)
	}
}
