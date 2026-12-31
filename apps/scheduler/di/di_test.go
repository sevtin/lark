package di

import (
	"testing"

	"go.uber.org/fx"

	"lark/apps/scheduler/internal/config"
)

func TestAppGraph(t *testing.T) {
	// 只校验依赖图，不构造或连接真实 MySQL。
	if err := fx.ValidateApp(appOptions(config.Config{})...); err != nil {
		t.Fatal(err)
	}
}
