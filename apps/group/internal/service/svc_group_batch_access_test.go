package service

import (
	"context"
	"errors"
	"lark/domain/repo"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_group"
	"testing"
)

type groupBatchConversations struct {
	repo.ConversationRepository
	err error
}

func (r groupBatchConversations) FindAccess(context.Context, []uint64) ([]*dto.Access, error) {
	return []*dto.Access{{ConvId: 1, ConvType: 2, MemberVer: 9, Permissions: 123}, {ConvId: 2, ConvType: 2}, {ConvId: 3, ConvType: 3}}, r.err
}

type groupBatchMembers struct {
	repo.ConversationMemberRepository
}

func (groupBatchMembers) FindAccess(context.Context, []uint64, uint64) ([]*dto.Access, error) {
	return []*dto.Access{{ConvId: 1, MemberUid: 42, Role: 1, BannedRights: 8, BannedUntilTs: 1000, Alias: "群昵称", JoinVer: 7}, {ConvId: 3, MemberUid: 42}}, nil
}
func TestGroupBatchAccessFiltersAndPreservesPermissionSnapshot(t *testing.T) {
	service := &groupService{conversations: groupBatchConversations{}, members: groupBatchMembers{}}
	resp, err := service.BatchAccess(t.Context(), &pb.BatchAccessReq{Uid: 42, ConvType: 2, ConvIds: []uint64{1, 2, 3}})
	if err != nil || len(resp.Data) != 1 {
		t.Fatalf("access=%v err=%v", resp, err)
	}
	a := resp.Data[0]
	if a.MemberUid != 42 || a.MemberVer != 9 || a.Role != 1 || a.BannedRights != 8 || a.BannedUntilTs != 1000 || a.Alias != "群昵称" || a.JoinVer != 7 || a.Permissions != 123 {
		t.Fatal("permission snapshot incomplete")
	}
	service.conversations = groupBatchConversations{err: errors.New("database offline")}
	if resp, err := service.BatchAccess(t.Context(), &pb.BatchAccessReq{Uid: 42, ConvType: 2, ConvIds: []uint64{1}}); err == nil || resp != nil {
		t.Fatal("database failure treated as no membership")
	}
}
