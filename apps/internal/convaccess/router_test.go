package convaccess

import (
	"context"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	friend_client "lark/apps/friend/client"
	group_client "lark/apps/group/client"
	dto "lark/pkg/proto/dto_msg"
	friend "lark/pkg/proto/pb_friend"
	group "lark/pkg/proto/pb_group"
	"testing"
)

type routingFriend struct {
	friend_client.FriendClient
	calls    int
	readOnly bool
}

func (c *routingFriend) Access(_ context.Context, req *friend.AccessReq, _ ...grpc.CallOption) (*friend.AccessResp, error) {
	c.calls++
	c.readOnly = req.ReadOnly
	return &friend.AccessResp{Data: &dto.Access{ConvId: req.ConvId, ConvType: req.ConvType, MemberUid: uint64(req.Uid), MemberVer: 9}}, nil
}

type routingGroup struct {
	group_client.GroupClient
	calls    int
	fail     bool
	mismatch bool
}

func (c *routingGroup) Access(_ context.Context, req *group.AccessReq, _ ...grpc.CallOption) (*group.AccessResp, error) {
	c.calls++
	if c.fail {
		return nil, status.Error(codes.Unavailable, "group unavailable")
	}
	kind := req.ConvType
	if c.mismatch {
		kind = 1
	}
	return &group.AccessResp{Data: &dto.Access{ConvId: req.ConvId, ConvType: kind, MemberUid: uint64(req.Uid), MemberVer: 27}}, nil
}
func TestAccessRoutesDirectlyAndNeverFallsBack(t *testing.T) {
	friends := new(routingFriend)
	groups := new(routingGroup)
	router := New(friends, groups)
	for _, kind := range []uint32{1, 2, 3} {
		result, err := router.Access(context.Background(), 10, 9, kind)
		if err != nil || result.Data.ConvType != kind {
			t.Fatalf("type %d: %v %v", kind, result, err)
		}
	}
	if friends.calls != 1 || groups.calls != 2 {
		t.Fatalf("friend=%d group=%d", friends.calls, groups.calls)
	}
	groups.fail = true
	if _, err := router.Access(context.Background(), 10, 9, 2); status.Code(err) != codes.Unavailable {
		t.Fatalf("service error hidden: %v", err)
	}
	if friends.calls != 1 {
		t.Fatal("group failure fell back to friend")
	}
	groups.fail = false
	groups.mismatch = true
	if _, err := router.Access(context.Background(), 10, 9, 2); status.Code(err) != codes.Internal {
		t.Fatalf("mismatched projection accepted: %v", err)
	}
	if _, err := router.Access(context.Background(), 10, 9, 0); status.Code(err) != codes.InvalidArgument {
		t.Fatalf("missing routing type accepted: %v", err)
	}
}

func TestReadAccessUsesNarrowPrivateProjection(t *testing.T) {
	friends := new(routingFriend)
	groups := new(routingGroup)
	router := New(friends, groups)
	if _, err := router.ReadAccess(t.Context(), 10, 9, 1); err != nil || !friends.readOnly {
		t.Fatalf("read access requested sending conditions: %v", err)
	}
	if _, err := router.Access(t.Context(), 10, 9, 1); err != nil || friends.readOnly {
		t.Fatalf("full access skipped sending conditions: %v", err)
	}
	groups.mismatch = true
	if _, err := router.ReadAccess(t.Context(), 10, 9, 2); status.Code(err) != codes.Internal {
		t.Fatalf("read access accepted mismatched group: %v", err)
	}
	groups.mismatch = false
	groups.fail = true
	if _, err := router.ReadAccess(t.Context(), 10, 9, 2); status.Code(err) != codes.Unavailable {
		t.Fatalf("read access hid live permission failure: %v", err)
	}
}
