package di

import (
	"testing"

	"go.uber.org/fx"

	"lark/apps/user/internal/config"
)

func TestAppDependencyGraph(t *testing.T) {
	if err := fx.ValidateApp(append(appOptions(&config.Config{}), fx.NopLogger)...); err != nil {
		t.Fatal(err)
	}
}
