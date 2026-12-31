package xdi

import (
	"testing"

	"go.uber.org/fx"

	"lark/pkg/common/xkfk"
	"lark/pkg/conf"
)

func TestDefaultAndNamedKafkaProducersCanCoexist(t *testing.T) {
	err := fx.ValidateApp(
		KafkaProducer(conf.KafkaProducer{}),
		NamedKafkaProducer("relation_tip", conf.KafkaProducer{}),
		fx.Invoke(func(*xkfk.Producer) {}),
		fx.Invoke(fx.Annotate(func(*xkfk.Producer) {}, fx.ParamTags(`name:"relation_tip"`))),
		fx.NopLogger,
	)
	if err != nil {
		t.Fatal(err)
	}
}
