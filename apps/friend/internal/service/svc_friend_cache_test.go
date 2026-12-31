package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"lark/domain/cache"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_friend"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mutationCache struct {
	cache.SocialQueryCache
	before func(context.Context, string) (string, error)
	after  func(context.Context, string, string) error
}

func (c *mutationCache) Invalidate(ctx context.Context, scope string) (string, error) {
	return c.before(ctx, scope)
}
func (c *mutationCache) ScheduleDelete(ctx context.Context, scope string, ticket string) error {
	return c.after(ctx, scope, ticket)
}

func TestUpdateRemarkSchedulesCompensationAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scheduled := false
	queries := &mutationCache{
		before: func(ctx context.Context, scope string) (string, error) {
			if scope != "friend" {
				t.Fatalf("unexpected scope: %s", scope)
			}
			cancel()
			return "durable-ticket", nil
		},
		after: func(ctx context.Context, scope string, ticket string) error {
			scheduled = true
			if ctx.Err() != nil || scope != "friend" || ticket != "durable-ticket" {
				t.Fatalf("invalid compensation: %v %s %s", ctx.Err(), scope, ticket)
			}
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > 3*time.Second {
				t.Fatal("compensation must have a bounded deadline")
			}
			return errors.New("schedule unavailable")
		},
	}
	service := &friendService{nowMillis: func() int64 { return 1234 }, cache: queries}
	// Business rejection needs no DB, but still schedules the durable ticket.
	response, err := service.UpdateRemark(ctx, &pb.UpdateRemarkReq{Uid: 42, TargetUid: 42})
	if err != nil || response.GetCode() != constant.FRIEND_RESULT_INVALID || !scheduled {
		t.Fatalf("compensation changed business result: %v %v scheduled=%v", response, err, scheduled)
	}
}

func TestUpdateRemarkStopsWhenPredeleteFails(t *testing.T) {
	queries := &mutationCache{
		before: func(context.Context, string) (string, error) {
			return "", errors.New("cache unavailable")
		},
		after: func(context.Context, string, string) error {
			t.Fatal("must not schedule without a durable ticket")
			return nil
		},
	}
	service := &friendService{nowMillis: func() int64 { return 1234 }, cache: queries}
	response, err := service.UpdateRemark(context.Background(), &pb.UpdateRemarkReq{Uid: 42, TargetUid: 42})
	if response != nil || status.Code(err) != codes.Unavailable {
		t.Fatalf("predelete failure must stop business execution: %v %v", response, err)
	}
}
