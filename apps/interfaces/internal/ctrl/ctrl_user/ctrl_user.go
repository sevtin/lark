package ctrl_user

import (
	"net/http"
	"regexp"
	"time"

	user_client "lark/apps/user/client"
	"lark/pkg/common/xgin"

	"github.com/gin-gonic/gin"
	"github.com/gin-gonic/gin/binding"
	"github.com/go-playground/validator/v10"
)

type UserCtrl struct {
	userClient user_client.UserClient
}

func NewUserCtrl(userClient user_client.UserClient) *UserCtrl {
	return &UserCtrl{
		userClient: userClient,
	}
}

// RegisterValidation is called once during gateway initialization, before any
// request can reach Gin's shared validator engine.

func RegisterValidation() error {
	v := binding.Validator.Engine().(*validator.Validate)
	rules := map[string]string{
		"countrycode": `^\+[1-9][0-9]{0,2}$`,
		"phone":       `^[1-9][0-9]{3,31}$`,
		"accountid":   `^[a-zA-Z][a-zA-Z0-9_]{4,31}$`,
	}
	for name, pattern := range rules {
		expression := regexp.MustCompile(pattern)
		if err := v.RegisterValidation(name, func(field validator.FieldLevel) bool {
			return expression.MatchString(field.Field().String())
		}); err != nil {
			return err
		}
	}
	if err := v.RegisterValidation("birthdate", func(field validator.FieldLevel) bool {
		value := field.Field().String()
		if value == "" {
			return true
		}
		_, err := time.Parse("2006-01-02", value)
		return err == nil
	}); err != nil {
		return err
	}
	return v.RegisterValidation("timezone", func(field validator.FieldLevel) bool {
		name := field.Field().String()
		if name == "" {
			return true
		}
		_, err := time.LoadLocation(name)
		return err == nil
	})
}

func bindRequest(ctx *gin.Context, req any) error {
	if ctx.Request.Method == http.MethodGet {
		return xgin.ShouldBindQuery(ctx, req)
	}
	return xgin.BindJSON(ctx, req)
}
