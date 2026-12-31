package xdi

import (
	"context"
	"fmt"

	"go.uber.org/fx"
	"gorm.io/gorm"

	"lark/pkg/common/xmysql"
	"lark/pkg/conf"
)

// Mysql provides an independent connection pool owned by this Fx application.
func Mysql(cfg conf.Mysql) fx.Option {
	return fx.Provide(mysqlConstructor(cfg))
}

// NamedMysql provides another independent pool, selected by an Fx name tag.
func NamedMysql(name string, cfg conf.Mysql) fx.Option {
	return fx.Provide(fx.Annotate(mysqlConstructor(cfg), fx.ResultTags(fmt.Sprintf("name:%q", name))))
}

func mysqlConstructor(cfg conf.Mysql) func(fx.Lifecycle) (*gorm.DB, error) {
	return func(lifecycle fx.Lifecycle) (*gorm.DB, error) {
		db, err := xmysql.NewClient(&cfg)
		if err != nil {
			return nil, err
		}
		lifecycle.Append(fx.Hook{
			OnStop: func(context.Context) error { return xmysql.Close(db) },
		})
		return db, nil
	}
}
