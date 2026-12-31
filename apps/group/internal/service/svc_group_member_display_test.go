package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"lark/domain/repo"
	dto "lark/pkg/proto/dto_group"
	user "lark/pkg/proto/dto_user"
	pb "lark/pkg/proto/pb_group"
)

type memberDisplayProfiles struct {
	repo.UserProfileRepository
	rows  []*user.UserDisplay
	ids   []int64
	calls int
	err   error
}

func (p *memberDisplayProfiles) FindDisplay(_ context.Context, ids []int64) ([]*user.UserDisplay, error) {
	p.calls++
	p.ids = slices.Clone(ids)
	return p.rows, p.err
}
func TestMemberNicknamesPreserveAliasAndHandleMissingProfiles(t *testing.T) {
	profiles := &memberDisplayProfiles{rows: []*user.UserDisplay{{Uid: 42, Nickname: "公开昵称", AvatarSmall: "https://example.test/avatar.png"}}}
	s := &groupService{profiles: profiles}
	rows := []*dto.ConversationMember{{MemberUid: 42, Alias: "群内别名"}, {MemberUid: 99, Nickname: "旧昵称", AvatarSmall: "stale-avatar"}}
	if err := s.fillMemberDisplay(t.Context(), rows); err != nil {
		t.Fatal(err)
	}
	if rows[0].Alias != "群内别名" || rows[0].Nickname != "公开昵称" || rows[0].AvatarSmall != "https://example.test/avatar.png" || rows[1].Nickname != "" || rows[1].AvatarSmall != "" || !slices.Equal(profiles.ids, []int64{42, 99}) {
		t.Fatalf("rows=%v ids=%v", rows, profiles.ids)
	}
	if err := s.fillMemberDisplay(t.Context(), nil); err != nil || profiles.calls != 1 {
		t.Fatal("empty list queried profiles")
	}
	profiles.err = errors.New("profile query failed")
	if err := s.fillMemberDisplay(t.Context(), rows); !errors.Is(err, profiles.err) {
		t.Fatalf("lost query failure: %v", err)
	}
}
func TestMemberQueriesRefreshNicknamesOutsideMembershipCache(t *testing.T) {
	for _, endpoint := range []string{"member_list", "member_detail", "self_detail"} {
		t.Run(endpoint, func(t *testing.T) {
			profiles := &memberDisplayProfiles{rows: []*user.UserDisplay{{Uid: 42, Nickname: "原昵称", AvatarSmall: "before.png"}}}
			queries := &retainedQueryCache{entries: map[string]proto.Message{}}
			s := &groupService{profiles: profiles, conversations: &versionedConversation{version: 1}, members: &versionedMembers{}, cache: queries}
			query := func() (*dto.ConversationMember, error) {
				switch endpoint {
				case "member_list":
					r, err := s.MemberList(t.Context(), &pb.MemberListReq{Uid: 42, ConvId: 9})
					if err != nil {
						return nil, err
					}
					return r.Data.Items[0], nil
				case "member_detail":
					r, err := s.MemberDetail(t.Context(), &pb.MemberDetailReq{Uid: 42, ConvId: 9, TargetUid: 42})
					if err != nil {
						return nil, err
					}
					return r.Data, nil
				default:
					r, err := s.SelfDetail(t.Context(), &pb.SelfDetailReq{Uid: 42, ConvId: 9})
					if err != nil {
						return nil, err
					}
					return r.Data, nil
				}
			}
			row, err := query()
			if err != nil || row.Nickname != "原昵称" {
				t.Fatalf("row=%v err=%v", row, err)
			}
			profiles.rows[0].Nickname = "新昵称"
			profiles.rows[0].AvatarSmall = "after.png"
			row, err = query()
			if err != nil || row.Nickname != "新昵称" || row.AvatarSmall != "after.png" || len(queries.entries) != 1 || profiles.calls != 2 {
				t.Fatalf("cached stale nickname: row=%v err=%v", row, err)
			}
			profiles.err = errors.New("profile unavailable")
			if _, err := query(); status.Code(err) != codes.Internal {
				t.Fatalf("profile failure hidden: %v", err)
			}
		})
	}
}

type displayPagedMembers struct{ versionedMembers }

func (displayPagedMembers) List(context.Context, uint64, uint64, int) ([]*dto.ConversationMember, error) {
	return []*dto.ConversationMember{{MemberUid: 42, Alias: "群内别名"}, {MemberUid: 43}, {MemberUid: 44}}, nil
}
func TestMemberListEnrichesOnlyReturnedPage(t *testing.T) {
	profiles := &memberDisplayProfiles{rows: []*user.UserDisplay{{Uid: 42, Nickname: "昵称一", AvatarSmall: "one.png"}, {Uid: 43, Nickname: "昵称二", AvatarSmall: "two.png"}}}
	s := &groupService{profiles: profiles, conversations: &versionedConversation{version: 1}, members: &displayPagedMembers{}, cache: &retainedQueryCache{entries: map[string]proto.Message{}}}
	resp, err := s.MemberList(t.Context(), &pb.MemberListReq{Uid: 42, ConvId: 9, Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !resp.Data.HasMore || resp.Data.NextId != 43 || len(resp.Data.Items) != 2 || !slices.Equal(profiles.ids, []int64{42, 43}) {
		t.Fatalf("response=%v ids=%v", resp, profiles.ids)
	}
	if resp.Data.Items[0].Alias != "群内别名" || resp.Data.Items[1].Nickname != "昵称二" || resp.Data.Items[1].AvatarSmall != "two.png" {
		t.Fatalf("missing display fields: %v", resp)
	}
}
