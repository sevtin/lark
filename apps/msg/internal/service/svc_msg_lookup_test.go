package service

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/repo"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_msg"
)

type recallDeleteStub struct {
	repo.MessageUserDeleteRepository
	err error
}

func (d recallDeleteStub) Exists(_ context.Context, _ uint64, seq uint64, _ uint64) (bool, error) {
	if seq == 4 {
		return d.err == nil, d.err
	}
	return false, nil
}

func TestRecallReferenceRespectsOriginalVisibility(t *testing.T) {
	reader := &messageReader{deletes: recallDeleteStub{}}
	for _, test := range []struct {
		name   string
		access *dto.Access
		ref    uint64
		code   codes.Code
	}{
		{name: "visible", access: &dto.Access{}, ref: 3, code: codes.OK},
		{name: "deleted", access: &dto.Access{}, ref: 4, code: codes.NotFound},
		{name: "before join", access: &dto.Access{MinVisibleSeq: 5}, ref: 3, code: codes.NotFound},
		{name: "global clear", access: &dto.Access{ClearSeq: 3}, ref: 3, code: codes.NotFound},
		{name: "personal clear", access: &dto.Access{MemberClearSeq: 3}, ref: 3, code: codes.NotFound},
		{name: "future reference", access: &dto.Access{}, ref: 11, code: codes.NotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := reader.checkVisibility(t.Context(), test.access, 7, &pb.Message{ConvId: 2, MsgSeq: 10, MsgType: pb.MsgType_MSG_TYPE_OPERATION_TIP, RefSeq: test.ref})
			if status.Code(err) != test.code {
				t.Fatalf("visibility code: %v", err)
			}
		})
	}
	failure := errors.New("original deletion lookup failed")
	reader.deletes = recallDeleteStub{err: failure}
	err := reader.checkVisibility(t.Context(), &dto.Access{}, 7, &pb.Message{ConvId: 2, MsgSeq: 10, MsgType: pb.MsgType_MSG_TYPE_OPERATION_TIP, RefSeq: 4})
	if !errors.Is(err, failure) {
		t.Fatalf("deletion failure concealed: %v", err)
	}
}
