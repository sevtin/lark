package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"lark/domain/repo"
	dto "lark/pkg/proto/dto_group"
	user "lark/pkg/proto/dto_user"
	pb "lark/pkg/proto/pb_group"
)

type requestDisplayRows struct {
	repo.GroupRequestRepository
	rows []*dto.GroupRequest
}

func (r requestDisplayRows) ListForApplicant(context.Context, uint64, uint64, bool, uint64, int, uint64) ([]*dto.GroupRequest, error) {
	return r.rows, nil
}

func (r requestDisplayRows) ListForGroups(context.Context, []uint64, bool, uint64, int, uint64) ([]*dto.GroupRequest, error) {
	return r.rows, nil
}

func TestRequestListReturnsApplicantDisplay(t *testing.T) {
	for _, sent := range []bool{false, true} {
		profiles := &memberDisplayProfiles{rows: []*user.UserDisplay{{Uid: 10, Nickname: "申请人", AvatarSmall: "applicant.png"}}}
		rows := []*dto.GroupRequest{
			{RequestId: 7, ConvId: 9, ApplicantUid: 10},
			{RequestId: 8, ConvId: 11, ApplicantUid: 10},
			{RequestId: 9, ConvId: 12, ApplicantUid: 20},
			{RequestId: 10, ConvId: 13, ApplicantUid: 30},
		}
		wantIDs := []int64{10, 20}
		if sent {
			for _, row := range rows {
				row.ApplicantUid = 10
			}
			wantIDs = []int64{10}
		}
		s := &groupService{requests: requestDisplayRows{rows: rows}, profiles: profiles, members: approvalGroupsStub{}, nowMillis: func() int64 { return 1000 }}
		req := &pb.RequestListReq{Uid: 10, Sent: sent, Pending: true, Limit: 3}
		resp, err := s.RequestList(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if !resp.Data.HasMore || resp.Data.NextId != 9 || len(resp.Data.Items) != 3 || profiles.calls != 1 || !slices.Equal(profiles.ids, wantIDs) {
			t.Fatalf("sent=%t response=%v profiles=%+v", sent, resp, profiles)
		}
		for _, row := range resp.Data.Items[:2] {
			if row.Nickname != "申请人" || row.AvatarSmall != "applicant.png" {
				t.Fatalf("missing applicant display: %v", row)
			}
		}
		if !sent && (resp.Data.Items[2].Nickname != "" || resp.Data.Items[2].AvatarSmall != "") {
			t.Fatal("missing profile must not inherit another applicant's display")
		}
		profiles.err = errors.New("profile unavailable")
		if _, err := s.RequestList(t.Context(), req); status.Code(err) != codes.Internal {
			t.Fatalf("profile error hidden: %v", err)
		}
	}
	s := &groupService{requests: requestDisplayRows{}, nowMillis: func() int64 { return 1000 }}
	if resp, err := s.RequestList(t.Context(), &pb.RequestListReq{Uid: 10, Sent: true}); err != nil || len(resp.Data.Items) != 0 {
		t.Fatalf("empty response=%v error=%v", resp, err)
	}
}
