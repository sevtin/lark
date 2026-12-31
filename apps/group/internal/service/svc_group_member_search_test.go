package service

import (
	"context"
	"errors"
	"testing"

	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/constant"
	groupdto "lark/pkg/proto/dto_group"
	msgdto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_group"

	"gorm.io/gorm"
)

type searchMembers struct {
	repo.ConversationMemberRepository
	role uint32
	err  error
}

func (m *searchMembers) Get(context.Context, uint64, uint64) (*msgdto.Access, error) {
	if m.err != nil {
		return nil, m.err
	}
	return &msgdto.Access{MemberUid: 42, Role: m.role}, nil
}

type memberSearchQueryStub struct {
	query.GroupMemberSearchQuery
	convID    uint64
	viewerUID uint64
	keyword   string
	limit     int
	calls     int
	err       error
}

type memberSearchConfig struct {
	repo.GroupConfigRepository
	policy uint32
}

func (c *memberSearchConfig) Get(context.Context, uint64) (*groupdto.GroupConfig, error) {
	return &groupdto.GroupConfig{MentionAllPolicy: c.policy}, nil
}

func (q *memberSearchQueryStub) Search(_ context.Context, convID uint64, viewerUID uint64, keyword string, limit int) ([]*groupdto.MemberSearchItem, error) {
	q.calls++
	q.convID, q.viewerUID, q.keyword, q.limit = convID, viewerUID, keyword, limit
	if q.err != nil {
		return nil, q.err
	}
	return []*groupdto.MemberSearchItem{{MemberUid: 43, Alias: "群内别名"}}, nil
}

func TestMemberSearchChecksAccessAndBoundsResults(t *testing.T) {
	members := &searchMembers{}
	search := new(memberSearchQueryStub)
	config := &memberSearchConfig{policy: constant.GroupMentionAllMembers}
	s := &groupService{conversations: &versionedConversation{version: 3}, members: members, configs: config, memberSearch: search}
	response, err := s.MemberSearch(t.Context(), &pb.MemberSearchReq{Uid: 42, ConvId: 9, Keyword: " 研发 "})
	if err != nil || response.GetData() == nil || !response.Data.CanMentionAll || len(response.Data.Items) != 1 {
		t.Fatalf("search response=%v err=%v", response, err)
	}
	if search.convID != 9 || search.viewerUID != 42 || search.keyword != "研发" || search.limit != memberSearchLimit {
		t.Fatalf("search arguments=%+v", search)
	}
	config.policy = constant.GroupMentionAllManagers
	response, err = s.MemberSearch(t.Context(), &pb.MemberSearchReq{Uid: 42, ConvId: 9})
	if err != nil || response.GetData().GetCanMentionAll() {
		t.Fatalf("ordinary member @all allowed while disabled: response=%v err=%v", response, err)
	}
	members.role = constant.ConversationRoleOwner
	response, err = s.MemberSearch(t.Context(), &pb.MemberSearchReq{Uid: 42, ConvId: 9})
	if err != nil || !response.GetData().GetCanMentionAll() {
		t.Fatalf("owner search response=%v err=%v", response, err)
	}
	members.err = gorm.ErrRecordNotFound
	response, err = s.MemberSearch(t.Context(), &pb.MemberSearchReq{Uid: 42, ConvId: 9})
	if err != nil || response.Code == 0 || search.calls != 3 {
		t.Fatalf("denied response=%v err=%v calls=%d", response, err, search.calls)
	}
}

func TestMemberSearchPreservesQueryFailures(t *testing.T) {
	search := &memberSearchQueryStub{err: errors.New("database unavailable")}
	s := &groupService{conversations: &versionedConversation{version: 1}, members: &searchMembers{}, configs: &memberSearchConfig{}, memberSearch: search}
	if _, err := s.MemberSearch(t.Context(), &pb.MemberSearchReq{Uid: 42, ConvId: 9}); err == nil {
		t.Fatal("query failure was ignored")
	}
}
