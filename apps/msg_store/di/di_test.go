package di

import (
	"testing"

	"go.uber.org/fx"
	"gorm.io/gorm"

	"lark/apps/msg_store/internal/service"
	"lark/pkg/common/xdi"
	"lark/pkg/conf"
)

func TestSequencesUseIndependentNamedPool(t *testing.T) {
	err := fx.ValidateApp(
		xdi.Mysql(conf.Mysql{}),
		xdi.NamedMysql("sequence", conf.Mysql{}),
		fx.Provide(fx.Annotate(newSequences, fx.ParamTags("", `name:"sequence"`))),
		fx.Invoke(func(*gorm.DB, *service.Sequences) {}),
		fx.NopLogger,
	)
	if err != nil {
		t.Fatal(err)
	}
}
