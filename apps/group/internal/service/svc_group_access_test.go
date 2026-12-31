package service

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"

	"lark/apps/history/testutil"
	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/proto/dto_group"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_group"
)

type accessConversation struct {
	repo.ConversationRepository
	data *dto.Access
}

func (r accessConversation) Get(context.Context, uint64) (*dto.Access, error) {
	return proto.Clone(r.data).(*dto.Access), nil
}

type accessMember struct {
	repo.ConversationMemberRepository
	queried bool
	missing bool
}

func (r *accessMember) Get(_ context.Context, _ uint64, uid uint64) (*dto.Access, error) {
	r.queried = true
	if r.missing {
		return nil, gorm.ErrRecordNotFound
	}
	return &dto.Access{MemberUid: uid, Role: 2, MinVisibleSeq: 11, MemberClearSeq: 12}, nil
}
func TestAccessValidatesTypeAndMembership(t *testing.T) {
	members := new(accessMember)
	service := &groupService{conversations: accessConversation{data: &dto.Access{ConvId: 9, ConvType: 2, PrivateUidLow: 10, PrivateUidHigh: 20, MemberVer: 27}}, members: members}
	result, err := service.Access(context.Background(), &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: 1})
	if err != nil || result.Code != constant.MSG_RESULT_INVALID_ARGUMENT || members.queried {
		t.Fatalf("wrong type queried membership or was accepted: %v %v", result, err)
	}
	result, err = service.Access(context.Background(), &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: 2})
	if err != nil || result.Code != 0 || result.Data.MemberUid != 10 || result.Data.MemberVer != 27 || result.Data.MinVisibleSeq != 11 || result.Data.MemberClearSeq != 12 {
		t.Fatalf("lost permission/history projection: %v %v", result, err)
	}
	members.missing = true
	result, err = service.Access(context.Background(), &pb.AccessReq{Uid: 10, ConvId: 9, ConvType: 2})
	if err != nil || result.Code != constant.MSG_RESULT_PERMISSION_DENIED {
		t.Fatalf("inactive member accepted: %v %v", result, err)
	}
}

type missingJoiningMember struct {
	repo.ConversationMemberRepository
}

func (missingJoiningMember) GetTx(context.Context, *gorm.DB, uint64, uint64) (*dto_group.ConversationMember, error) {
	return nil, gorm.ErrRecordNotFound
}

type unavailableMessageHead struct {
	repo.MessageCommitHeadRepository
}

func (unavailableMessageHead) CommittedSeq(context.Context, uint64) (uint64, error) {
	return 0, errors.New("message storage unavailable")
}

func TestJoinFailsWithoutPublishingMembershipWhenMessageWatermarkFails(t *testing.T) {
	service := &groupService{
		members: missingJoiningMember{},
		history: testutil.NewMessageQueryClient(t, testutil.MessageQueryDependencies{Heads: unavailableMessageHead{}}),
	}
	conversation := &dto_group.Conversation{ConvId: 9, MemberCount: 2, MemberVer: 3}
	err := service.joinMember(t.Context(), &gorm.DB{}, conversation, 42, 7, 0, &dto_group.GroupConfig{MemberLimit: 100}, 1)
	if err == nil || conversation.MemberCount != 2 || conversation.MemberVer != 3 {
		t.Fatalf("failed head query changed membership: %v %v", conversation, err)
	}
}

type approvalMember struct {
	repo.ConversationMemberRepository
	checks int
}

func (r *approvalMember) Get(context.Context, uint64, uint64) (*dto.Access, error) {
	r.checks++
	member := &dto.Access{MemberUid: 10, Role: constant.ConversationRoleAdmin}
	if r.checks == 1 {
		member.AdminRights = constant.ConversationAdminInvite
	}
	return member, nil
}

type approvalRequests struct{ repo.GroupRequestRepository }

func (approvalRequests) List(context.Context, uint64, uint64, int) ([]*dto_group.GroupRequest, error) {
	return nil, nil
}

func TestRequestListChecksApprovalRightOnEveryRequest(t *testing.T) {
	members := new(approvalMember)
	service := &groupService{
		conversations: accessConversation{data: &dto.Access{ConvId: 9, ConvType: constant.ConversationTypeGroup}},
		members:       members,
		requests:      approvalRequests{},
	}
	response, err := service.RequestList(t.Context(), &pb.RequestListReq{Uid: 10, ConvId: 9})
	if err != nil || response.GetCode() != 0 {
		t.Fatalf("authorized list: %v %v", response, err)
	}
	response, err = service.RequestList(t.Context(), &pb.RequestListReq{Uid: 10, ConvId: 9})
	if err != nil || response.GetCode() != constant.GROUP_RESULT_FORBIDDEN || response.GetData() != nil || members.checks != 2 {
		t.Fatalf("RequestList() = %v, %v, permission checks = %d", response, err, members.checks)
	}
}
