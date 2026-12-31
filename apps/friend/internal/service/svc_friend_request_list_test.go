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

type requestDisplayRows struct {
	repo.FriendRequestRepository
	rows []*dto.FriendRequest
}

func (r requestDisplayRows) List(context.Context, uint64, bool, uint64, int) ([]*dto.FriendRequest, error) {
	return r.rows, nil
}

func (r requestDisplayRows) ListPending(context.Context, uint64, bool, uint64, int, uint64) ([]*dto.FriendRequest, error) {
	return r.rows, nil
}

func TestRequestListReturnsCounterpartyDisplay(t *testing.T) {
	for _, sent := range []bool{false, true} {
		for _, pending := range []bool{false, true} {
			profiles := &displayProfiles{}
			rows := []*dto.FriendRequest{
				{RequestId: 7, SenderUid: 2, ReceiverUid: 10},
				{RequestId: 8, SenderUid: 2, ReceiverUid: 10},
				{RequestId: 9, SenderUid: 3, ReceiverUid: 10},
				{RequestId: 10, SenderUid: 4, ReceiverUid: 10},
			}
			if sent {
				for _, row := range rows {
					row.SenderUid, row.ReceiverUid = row.ReceiverUid, row.SenderUid
				}
			}
			s := &friendService{requests: requestDisplayRows{rows: rows}, profiles: profiles, nowMillis: func() int64 { return 1000 }}
			req := &pb.RequestListReq{Uid: 10, Sent: sent, Pending: pending, Limit: 3}
			resp, err := s.RequestList(t.Context(), req)
			if err != nil {
				t.Fatal(err)
			}
			if !resp.Data.HasMore || resp.Data.NextId != 9 || len(resp.Data.Items) != 3 || profiles.calls != 1 || !slices.Equal(profiles.ids, []int64{2, 3}) {
				t.Fatalf("sent=%t pending=%t response=%v profiles=%+v", sent, pending, resp, profiles)
			}
			for _, row := range resp.Data.Items[:2] {
				if row.Nickname != "公开昵称" || row.AvatarSmall != "avatar" {
					t.Fatalf("missing display: %v", row)
				}
			}
			if resp.Data.Items[2].Nickname != "" || resp.Data.Items[2].AvatarSmall != "" {
				t.Fatal("missing profile must not inherit another user's display")
			}
			profiles.err = errors.New("profile unavailable")
			if _, err := s.RequestList(t.Context(), req); status.Code(err) != codes.Internal {
				t.Fatalf("profile error hidden: %v", err)
			}
		}
	}
	// 空列表无需读取资料。
	s := &friendService{requests: requestDisplayRows{}}
	if resp, err := s.RequestList(t.Context(), &pb.RequestListReq{Uid: 10}); err != nil || len(resp.Data.Items) != 0 {
		t.Fatalf("empty response=%v error=%v", resp, err)
	}
}
