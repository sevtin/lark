package proto_test

import (
	"path"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	"lark/domain/po"
	_ "lark/pkg/proto/dto_friend"
	_ "lark/pkg/proto/dto_group"
	_ "lark/pkg/proto/dto_msg"
	_ "lark/pkg/proto/dto_user"
	_ "lark/pkg/proto/pb_conversation"
	event "lark/pkg/proto/pb_event"
	_ "lark/pkg/proto/pb_friend"
	_ "lark/pkg/proto/pb_group"
	_ "lark/pkg/proto/pb_history"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
	_ "lark/pkg/proto/pb_oss"
	_ "lark/pkg/proto/pb_user"
)

func TestProtocolNamingAndRPCBoundaries(t *testing.T) {
	pascal := regexp.MustCompile(`^[A-Z][A-Za-z0-9]*$`)
	snake := regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	protoregistry.GlobalFiles.RangeFiles(func(file protoreflect.FileDescriptor) bool {
		if !strings.HasPrefix(file.Path(), "pkg/proto/") {
			return true
		}
		if string(file.Package()) != path.Base(path.Dir(file.Path())) {
			t.Errorf("%s package must match its business directory", file.Path())
		}
		for i := 0; i < file.Messages().Len(); i++ {
			message := file.Messages().Get(i)
			if !pascal.MatchString(string(message.Name())) {
				t.Errorf("message name %s must use PascalCase", message.FullName())
			}
			if strings.HasPrefix(string(file.Package()), "dto_") && (strings.HasSuffix(string(message.Name()), "Req") || strings.HasSuffix(string(message.Name()), "Resp")) {
				t.Errorf("RPC envelope %s belongs in its service package", message.FullName())
			}
			for j := 0; j < message.Fields().Len(); j++ {
				field := message.Fields().Get(j)
				if !snake.MatchString(string(field.Name())) {
					t.Errorf("field %s must use snake_case", field.FullName())
				}
			}
			if strings.HasSuffix(string(message.Name()), "Resp") {
				code, msg := message.Fields().ByName("code"), message.Fields().ByName("msg")
				if code == nil || code.Number() != 1 || code.Kind() != protoreflect.Int32Kind || msg == nil || msg.Number() != 2 || msg.Kind() != protoreflect.StringKind {
					t.Errorf("%s must start with int32 code=1 and string msg=2", message.FullName())
				}
				for j := 0; j < message.Fields().Len(); j++ {
					field := message.Fields().Get(j)
					if field.Number() > 2 && (field.Name() != "data" || field.Number() != 3) {
						t.Errorf("%s response payload must use the data field at number 3", message.FullName())
					}
				}
			}
		}
		for i := 0; i < file.Services().Len(); i++ {
			service := file.Services().Get(i)
			if !pascal.MatchString(string(service.Name())) {
				t.Errorf("service name %s must use PascalCase", service.FullName())
			}
			for j := 0; j < service.Methods().Len(); j++ {
				method := service.Methods().Get(j)
				if !pascal.MatchString(string(method.Name())) {
					t.Errorf("RPC name %s must use PascalCase", method.FullName())
				}
				if !strings.HasSuffix(string(method.Input().Name()), "Req") || !strings.HasSuffix(string(method.Output().Name()), "Resp") {
					t.Errorf("%s must use Req/Resp message names", method.FullName())
				}
				if method.Input().ParentFile().Package() != file.Package() || method.Output().ParentFile().Package() != file.Package() {
					t.Errorf("%s RPC envelopes must belong to service package", method.FullName())
				}
			}
		}
		return true
	})
}

// 事件信封按类型解码正文，不能声明没有对应正文的事件类型。
func TestEventTypesHaveDefinedBodies(t *testing.T) {
	file := event.File_pkg_proto_pb_event_event_proto
	values := event.EventType_EVENT_TYPE_UNSPECIFIED.Descriptor().Values()
	for i := 0; i < values.Len(); i++ {
		value := values.Get(i)
		if value.Number() == 0 {
			continue
		}
		var body strings.Builder
		for _, word := range strings.Split(strings.TrimPrefix(string(value.Name()), "EVENT_TYPE_"), "_") {
			body.WriteString(word[:1] + strings.ToLower(word[1:]))
		}
		body.WriteString("Event")
		if file.Messages().ByName(protoreflect.Name(body.String())) == nil {
			t.Errorf("%s has no corresponding %s body", value.FullName(), body.String())
		}
	}
}

// 已持久化消息及批量发送快照复用表列名称，协议控制字段不套用此约束。
func TestMessageDataFieldsFollowStorageColumnNames(t *testing.T) {
	columns := func(model reflect.Type) map[string]bool {
		names := map[string]bool{}
		for i := 0; i < model.NumField(); i++ {
			for _, tag := range strings.Split(model.Field(i).Tag.Get("gorm"), ";") {
				if strings.HasPrefix(tag, "column:") {
					names[strings.TrimPrefix(tag, "column:")] = true
				}
			}
		}
		return names
	}
	messageColumns := columns(reflect.TypeOf(po.Message{}))
	targetColumns := columns(reflect.TypeOf(po.Message{}))
	for name := range columns(reflect.TypeOf(po.Conversation{})) {
		targetColumns[name] = true
	}
	for _, test := range []struct {
		descriptor protoreflect.MessageDescriptor
		columns    map[string]bool
	}{
		{(&msg.Message{}).ProtoReflect().Descriptor(), messageColumns},
		{(&msg.MessagePreview{}).ProtoReflect().Descriptor(), messageColumns},
		{(&mq.BatchForwardTarget{}).ProtoReflect().Descriptor(), targetColumns},
	} {
		for i := 0; i < test.descriptor.Fields().Len(); i++ {
			field := test.descriptor.Fields().Get(i)
			if !test.columns[string(field.Name())] {
				t.Errorf("%s must reuse its storage column name", field.FullName())
			}
		}
	}
}
