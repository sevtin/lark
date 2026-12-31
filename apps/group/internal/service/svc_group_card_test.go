package service

import (
	"context"
	"gorm.io/gorm"
	"lark/domain/repo"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_group"
	"testing"
)

type cardConversationRepo struct {
	repo.ConversationRepository
	row *dto.GroupCard
}

func (r cardConversationRepo) GroupCard(context.Context, uint64) (*dto.GroupCard, error) {
	return r.row, nil
}

type cardMemberRepo struct {
	repo.ConversationMemberRepository
	row *dto.ConversationMember
}

func (r cardMemberRepo) CardMembership(context.Context, uint64, uint64) (*dto.ConversationMember, error) {
	if r.row == nil {
		return nil, gorm.ErrRecordNotFound
	}
	return r.row, nil
}

type cardConfigRepo struct {
	repo.GroupConfigRepository
	row *dto.GroupConfig
}

func (r cardConfigRepo) Get(context.Context, uint64) (*dto.GroupConfig, error) { return r.row, nil }

type cardRequestRepo struct {
	repo.GroupRequestRepository
	pending bool
}

func (r cardRequestRepo) HasPending(context.Context, uint64, uint64, uint64) (bool, error) {
	return r.pending, nil
}
func TestCardSeparatesPreviewMembershipAndJoinPolicy(t *testing.T) {
	tests := []struct {
		name                                   string
		member                                 *dto.ConversationMember
		policy                                 uint32
		pending, full, closed, canJoin, joined bool
		hint                                   string
	}{
		{name: "owner", member: &dto.ConversationMember{MemberStatus: constant.ConversationMemberActive, Role: constant.ConversationRoleOwner}, joined: true},
		{name: "admin", member: &dto.ConversationMember{MemberStatus: constant.ConversationMemberActive, Role: constant.ConversationRoleAdmin, AdminRights: 8}, joined: true},
		{name: "member", member: &dto.ConversationMember{MemberStatus: constant.ConversationMemberActive}, joined: true},
		{name: "open", policy: constant.GroupJoinPolicyOpen, canJoin: true},
		{name: "approval", policy: constant.GroupJoinPolicyApproval, canJoin: true, hint: "需要群主或有权限的管理员审核"},
		{name: "invite", policy: constant.GroupJoinPolicyInviteOnly, hint: "此群仅限邀请加入，请联系群成员"},
		{name: "pending", policy: constant.GroupJoinPolicyApproval, pending: true, hint: "申请已发送，等待管理员审核"},
		{name: "full", full: true, hint: "群成员人数已满"},
		{name: "banned", member: &dto.ConversationMember{MemberStatus: constant.ConversationMemberBanned}, hint: "当前无法加入此群"},
		{name: "dissolved", closed: true, hint: "群聊已解散"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := &dto.GroupCard{ConvId: 40, ConvName: "名片群", MemberCount: 2}
			if tt.full {
				row.MemberCount = 10
			}
			if tt.closed {
				row.ConvStatus = constant.ConversationStatusClosed
			}
			s := &groupService{conversations: cardConversationRepo{row: row}, members: cardMemberRepo{row: tt.member}, configs: cardConfigRepo{row: &dto.GroupConfig{JoinPolicy: tt.policy, MemberLimit: 10}}, requests: cardRequestRepo{pending: tt.pending}, nowMillis: func() int64 { return 1000 }}
			result, err := s.Card(t.Context(), &pb.CardReq{Uid: 20, ConvId: 40})
			if err != nil {
				t.Fatal(err)
			}
			if result.Data.CanJoin != tt.canJoin || result.Data.IsMember != tt.joined || result.Data.JoinHint != tt.hint {
				t.Fatalf("wrong state: %v", result)
			}
			if tt.joined && (result.Data.Role != tt.member.Role || result.Data.AdminRights != tt.member.AdminRights) {
				t.Fatalf("lost role: %v", result)
			}
		})
	}
}
