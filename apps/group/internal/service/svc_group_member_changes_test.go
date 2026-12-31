package service

import (
	"context"
	"errors"
	"math"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/domain/repo"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_group"
)

type conversationLookup struct {
	repo.ConversationRepository
	err error
}

func (c conversationLookup) Get(context.Context, uint64) (*dto.Access, error) {
	if c.err != nil {
		return nil, c.err
	}
	return &dto.Access{ConvId: 1}, nil
}

func TestListMembersConversationLookupErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		code codes.Code
	}{
		{name: "deleted conversation", err: gorm.ErrRecordNotFound, code: codes.NotFound},
		{name: "database failure", err: errors.New("database unavailable"), code: codes.Internal},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := &groupService{conversations: conversationLookup{err: test.err}}
			_, err := service.ListMembers(t.Context(), &pb.ListMembersReq{ConvId: 1})
			if status.Code(err) != test.code {
				t.Fatalf("code = %v, want %v", status.Code(err), test.code)
			}
		})
	}
}

type memberLookup struct {
	repo.ConversationMemberRepository
	versions []uint64
	calls    int
	queried  bool
}

func (m *memberLookup) LatestVersion(context.Context, uint64) (uint64, error) {
	v := m.versions[min(m.calls, len(m.versions)-1)]
	m.calls++
	return v, nil
}
func (m *memberLookup) Changes(context.Context, uint64, uint64, uint64, int) ([]*dto.MemberChange, error) {
	m.queried = true
	return []*dto.MemberChange{{MemberUid: 3, MemberVer: 2, MemberStatus: 2}}, nil
}
func TestListMembersRejectsMovingVersion(t *testing.T) {
	members := &memberLookup{versions: []uint64{2, 3}}
	service := &groupService{conversations: conversationLookup{}, members: members}
	if _, err := service.ListMembers(context.Background(), &pb.ListMembersReq{ConvId: 1}); status.Code(err) != codes.Aborted {
		t.Fatalf("moving page accepted: %v", err)
	}
	expected := uint64(1)
	members.calls = 0
	members.queried = false
	if _, err := service.ListMembers(context.Background(), &pb.ListMembersReq{ConvId: 1, ExpectedVer: &expected}); status.Code(err) != codes.Aborted {
		t.Fatalf("stale cursor accepted: %v", err)
	}
	if members.queried {
		t.Fatal("queried rows despite stale cursor")
	}
}
func TestListMembersCurrentVersionOnlyChecksMaximum(t *testing.T) {
	members := &memberLookup{versions: []uint64{2}}
	service := &groupService{conversations: conversationLookup{}, members: members}
	response, err := service.ListMembers(context.Background(), &pb.ListMembersReq{ConvId: 1, AfterVer: 2, AfterUid: math.MaxUint64})
	if err != nil {
		t.Fatal(err)
	}
	if members.queried || members.calls != 1 || response.GetData().GetMemberVer() != 2 || len(response.GetData().GetMembers()) != 0 {
		t.Fatal("unchanged version queried members")
	}
}
