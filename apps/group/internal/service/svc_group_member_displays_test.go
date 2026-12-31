package service

import (
	"context"
	"slices"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"lark/apps/internal/convaccess"
	"lark/domain/repo"
	dto "lark/pkg/proto/dto_group"
	user "lark/pkg/proto/dto_user"
	pb "lark/pkg/proto/pb_group"
)

type displayMemberRepo struct {
	repo.ConversationMemberRepository
	ids   []uint64
	calls int
}

func (r *displayMemberRepo) FindDisplays(_ context.Context, _ uint64, ids []uint64) ([]*dto.MemberSearchItem, error) {
	r.calls++
	r.ids = slices.Clone(ids)
	return []*dto.MemberSearchItem{{MemberUid: 20, Alias: "群内昵称"}}, nil
}
func TestMemberDisplaysUsesBoundedExplicitBatchAndPreservesAlias(t *testing.T) {
	members := new(displayMemberRepo)
	profiles := &memberDisplayProfiles{rows: []*user.UserDisplay{{Uid: 20, Nickname: "个人昵称", AvatarSmall: "profile.png"}, {Uid: 30, Nickname: "仅个人昵称"}}}
	s := &groupService{members: members, profiles: profiles}
	response, err := s.MemberDisplays(t.Context(), &pb.MemberDisplaysReq{ConvId: 40, MemberUids: []uint64{30, 20, 20}})
	if err != nil {
		t.Fatal(err)
	}
	if members.calls != 1 || profiles.calls != 1 || !slices.Equal(members.ids, []uint64{20, 30}) {
		t.Fatalf("not an explicit unique batch: %v", members.ids)
	}
	if len(response.Data) != 2 || response.Data[0].Alias != "群内昵称" || response.Data[0].Nickname != "个人昵称" || response.Data[0].AvatarSmall != "profile.png" || response.Data[1].Nickname != "仅个人昵称" {
		t.Fatalf("lost member display: %v", response)
	}
	_, err = s.MemberDisplays(t.Context(), &pb.MemberDisplaysReq{ConvId: 40, MemberUids: make([]uint64, convaccess.MaxExplicitMemberTargets+1)})
	if status.Code(err) != codes.InvalidArgument || members.calls != 1 {
		t.Fatalf("unbounded lookup: %v", err)
	}
}
