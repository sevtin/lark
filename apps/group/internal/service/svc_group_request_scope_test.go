package service

import (
	"context"
	"lark/domain/repo"
	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_group"
	"testing"
)

type approvalGroupsStub struct {
	repo.ConversationMemberRepository
}

func (approvalGroupsStub) ApprovalGroups(_ context.Context, uid uint64) ([]uint64, error) {
	if uid != 10 {
		panic("untrusted uid")
	}
	return []uint64{9}, nil
}

type scopedRequestsStub struct {
	repo.GroupRequestRepository
	sent bool
}

func (r scopedRequestsStub) ListForApplicant(_ context.Context, uid uint64, convID uint64, pending bool, afterID uint64, limit int, now uint64) ([]*dto.GroupRequest, error) {
	if uid != 10 || convID != 0 || !r.sent {
		panic("applicant scope lost")
	}
	return []*dto.GroupRequest{{RequestId: 7, ConvId: 8, ApplicantUid: 10}}, nil
}
func (r scopedRequestsStub) ListForGroups(_ context.Context, ids []uint64, pending bool, afterID uint64, limit int, now uint64) ([]*dto.GroupRequest, error) {
	if r.sent || len(ids) != 1 || ids[0] != 9 || !pending {
		panic("approval scope lost")
	}
	return []*dto.GroupRequest{{RequestId: 8, ConvId: 9, ApplicantUid: 20}}, nil
}
func TestRequestListScopesOwnApplicationsAndReviewerGroups(t *testing.T) {
	for _, sent := range []bool{true, false} {
		s := &groupService{nowMillis: func() int64 { return 1000 }, requests: scopedRequestsStub{sent: sent}, profiles: &memberDisplayProfiles{}}
		if !sent {
			s.members = approvalGroupsStub{}
		}
		resp, err := s.RequestList(t.Context(), &pb.RequestListReq{Uid: 10, Sent: sent, Pending: !sent})
		if err != nil || resp.Code != 0 || len(resp.Data.Items) != 1 {
			t.Fatalf("sent=%t response=%v error=%v", sent, resp, err)
		}
		if sent && resp.Data.Items[0].ApplicantUid != 10 || !sent && resp.Data.Items[0].ConvId != 9 {
			t.Fatal("resource scope expanded")
		}
	}
}
