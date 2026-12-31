package service

import (
	"context"
	"testing"

	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_msg"
)

// No dependencies are installed: requests without an identity must stop before reads or publication.
func TestMissingRPCIdentityStopsBeforeBusinessExecution(t *testing.T) {
	s := new(msgService)
	ctx := context.Background()
	cases := []struct {
		name string
		call func() (int32, error)
	}{
		{"send", func() (int32, error) { r, e := s.Send(ctx, &pb.SendReq{}); return r.GetCode(), e }},
		{"read", func() (int32, error) { r, e := s.MarkRead(ctx, &pb.MarkReadReq{}); return r.GetCode(), e }},
		{"recall", func() (int32, error) { r, e := s.Recall(ctx, &pb.RecallReq{}); return r.GetCode(), e }},
		{"update", func() (int32, error) { r, e := s.Update(ctx, &pb.UpdateReq{}); return r.GetCode(), e }},
		{"delete", func() (int32, error) { r, e := s.Delete(ctx, &pb.DeleteReq{}); return r.GetCode(), e }},
		{"pin", func() (int32, error) { r, e := s.Pin(ctx, &pb.PinReq{}); return r.GetCode(), e }},
		{"unpin", func() (int32, error) { r, e := s.Unpin(ctx, &pb.UnpinReq{}); return r.GetCode(), e }},
		{"forward", func() (int32, error) { r, e := s.Forward(ctx, &pb.ForwardReq{}); return r.GetCode(), e }},
		{"nil", func() (int32, error) { r, e := s.Send(ctx, nil); return r.GetCode(), e }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, err := tc.call()
			if err != nil || code != constant.MSG_RESULT_INVALID_ARGUMENT {
				t.Fatalf("code=%d err=%v", code, err)
			}
		})
	}
}
