package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/apps/user/internal/config"
	"lark/domain/cache"
	pb "lark/pkg/proto/pb_user"
)

type verificationCacheStub struct {
	cache.UserCodeCache
	reserved  string
	cancelled string
	t         *testing.T
}

func (*verificationCacheStub) Allow(context.Context, string, int64, time.Duration) error {
	return nil
}

func (f *verificationCacheStub) Reserve(_ context.Context, _, _, _, code string) error {
	f.reserved = code
	return nil
}

func (f *verificationCacheStub) Cancel(ctx context.Context, _, _, _, code string) error {
	f.t.Helper()
	if ctx.Err() != nil {
		f.t.Fatalf("cleanup inherited cancellation: %v", ctx.Err())
	}
	f.cancelled = code
	return nil
}

type rejectedCodeSender struct{ cancel context.CancelFunc }

func (f rejectedCodeSender) Send(context.Context, string, string, string, string) error {
	f.cancel()
	return errors.New("delivery rejected")
}

func TestSendCodeRevokesReservationAfterDeliveryFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store := &verificationCacheStub{t: t}
	s := &userService{
		cfg: &config.Config{Code: config.Code{Mode: "webhook"}}, codeCache: store,
		sender: rejectedCodeSender{cancel: cancel}, newVerificationCode: func() (string, error) { return "123456", nil },
	}
	resp, err := s.SendCode(ctx, &pb.SendCodeReq{Purpose: "sign_up", Phone: "123", CountryCode: "86"})
	if status.Code(err) != codes.Internal || resp != nil || store.reserved != "123456" || store.cancelled != store.reserved {
		t.Fatalf("SendCode() = %v, %v; reserved = %t, cancelled = %t", resp, err, store.reserved != "", store.cancelled != "")
	}
}
