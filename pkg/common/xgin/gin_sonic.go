package xgin

import (
	"errors"
	"io"
	"net/http"

	"github.com/bytedance/sonic"
	"github.com/gin-gonic/gin/binding"
)

type sonicJSONBinding struct{ strict bool }

var SonicJSON binding.BindingBody = sonicJSONBinding{}
var SonicJSONStrict binding.BindingBody = sonicJSONBinding{strict: true}
var strictSonic = sonic.Config{DisallowUnknownFields: true}.Froze()

func (sonicJSONBinding) Name() string { return "json" }

func (b sonicJSONBinding) Bind(req *http.Request, target any) error {
	if req == nil || req.Body == nil {
		return errors.New("JSON request body is required")
	}
	data, err := io.ReadAll(io.LimitReader(req.Body, (1<<20)+1))
	if err != nil {
		return err
	}
	if len(data) > 1<<20 {
		return errors.New("JSON request body exceeds 1 MiB")
	}
	return b.BindBody(data, target)
}

func (b sonicJSONBinding) BindBody(data []byte, target any) error {
	config := sonic.ConfigDefault
	if b.strict {
		config = strictSonic
	}
	if err := config.Unmarshal(data, target); err != nil {
		return err
	}
	return binding.Validator.ValidateStruct(target)
}
