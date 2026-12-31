package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"lark/domain/repo"
	dto "lark/pkg/proto/dto_friend"
	pb "lark/pkg/proto/pb_friend"
)

type blockedDisplayRows struct {
	repo.UserBlockRepository
	rows []*dto.UserBlock
}

func (r blockedDisplayRows) List(context.Context, uint64, uint64, int) ([]*dto.UserBlock, error) {
	return r.rows, nil
}

func TestBlockedListReturnsBlockedUserDisplayWithoutFriendCache(t *testing.T) {
	profiles := &displayProfiles{}
	s := &friendService{blocks: blockedDisplayRows{rows: []*dto.UserBlock{
		{BlockId: 7, BlockedUid: 2}, {BlockId: 8, BlockedUid: 3}, {BlockId: 9, BlockedUid: 4},
	}}, profiles: profiles}
	response, err := s.loadBlockedList(t.Context(), &pb.BlockedListReq{Uid: 10, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	data := response.Data
	if len(data.Items) != 2 || !data.HasMore || data.NextId != 8 || profiles.calls != 1 || !slices.Equal(profiles.ids, []int64{2, 3}) {
		t.Fatalf("wrong page or display query: %v %+v", data, profiles)
	}
	if data.Items[0].Nickname != "公开昵称" || data.Items[0].AvatarSmall != "avatar" {
		t.Fatalf("missing blocked user display: %v", data.Items[0])
	}
	if data.Items[1].Nickname != "" || data.Items[1].AvatarSmall != "" {
		t.Fatal("wrong user's profile copied")
	}
	profiles.err = errors.New("profile unavailable")
	if _, err := s.loadBlockedList(t.Context(), &pb.BlockedListReq{Uid: 10, Limit: 2}); status.Code(err) != codes.Internal {
		t.Fatalf("profile failure hidden: %v", err)
	}
	s = &friendService{blocks: blockedDisplayRows{}}
	if response, err := s.loadBlockedList(t.Context(), &pb.BlockedListReq{Uid: 10}); err != nil || len(response.Data.Items) != 0 {
		t.Fatalf("empty list queried profiles: %v %v", response, err)
	}
}
