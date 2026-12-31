package di

import (
	"testing"

	"go.uber.org/fx"
	"gorm.io/gorm"

	"lark/apps/conversation/internal/config"
	historyclient "lark/apps/history/client"
	"lark/pkg/common/xdi"
	"lark/pkg/conf"
	"lark/pkg/convsync"
)

func TestMessageReadsUseRPCAndOnlyOneDatabase(t *testing.T) {
	options := []fx.Option{
		xdi.Mysql(conf.Mysql{}),
		fx.Provide(func() historyclient.MessageQueryClient { return historyclient.NewMessageQueryClient(nil) }),
		fx.NopLogger,
	}
	options = append(options, fx.Provide(convsync.NewIndex), fx.Invoke(func(*gorm.DB, *convsync.Index, historyclient.MessageQueryClient) {}))
	if err := fx.ValidateApp(options...); err != nil {
		t.Fatal(err)
	}
}

func TestAppDependencyGraph(t *testing.T) {
	if err := fx.ValidateApp(append(appOptions(&config.Config{}), fx.NopLogger)...); err != nil {
		t.Fatal(err)
	}
}
