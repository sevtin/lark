package service

import (
	"context"
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"google.golang.org/protobuf/proto"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	frienddto "lark/pkg/proto/dto_friend"
	dto "lark/pkg/proto/dto_group"
	event "lark/pkg/proto/pb_event"
	pb "lark/pkg/proto/pb_group"
	"testing"
)

type groupEventRecorder struct {
	send func([]uint64, event.EventType, proto.Message) error
}

func (n groupEventRecorder) Send(_ context.Context, targets []uint64, _ uint64, kind event.EventType, body proto.Message) error {
	return n.send(targets, kind, body)
}

type eventConversation struct{ repo.ConversationRepository }

func (eventConversation) LockTx(context.Context, *gorm.DB, uint64) (*dto.Conversation, error) {
	return &dto.Conversation{ConvId: 9, ConvType: constant.ConversationTypeGroup, MemberCount: 2, MemberVer: 3}, nil
}
func (eventConversation) UpdateTx(context.Context, *gorm.DB, uint64, map[string]any) error {
	return nil
}

type eventConfig struct{ repo.GroupConfigRepository }

func (eventConfig) GetTx(context.Context, *gorm.DB, uint64) (*dto.GroupConfig, error) {
	return &dto.GroupConfig{JoinPolicy: constant.GroupJoinPolicyApproval, MemberLimit: 100}, nil
}

type eventMembers struct {
	repo.ConversationMemberRepository
	remove bool
}

func (m eventMembers) GetTx(_ context.Context, _ *gorm.DB, _ uint64, uid uint64) (*dto.ConversationMember, error) {
	if !m.remove {
		return nil, gorm.ErrRecordNotFound
	}
	role := constant.ConversationRoleMember
	if uid == 10 {
		role = constant.ConversationRoleOwner
	}
	return &dto.ConversationMember{ConvId: 9, MemberUid: uid, Role: role}, nil
}
func (eventMembers) UpdateTx(context.Context, *gorm.DB, uint64, uint64, map[string]any) error {
	return nil
}
func (eventMembers) ApprovalUIDsTx(context.Context, *gorm.DB, uint64) ([]uint64, error) {
	return []uint64{10, 30}, nil
}

type eventRequests struct {
	repo.GroupRequestRepository
	duplicate   bool
	createError error
}

func (r eventRequests) PendingTx(context.Context, *gorm.DB, uint64, uint64, uint64) (*dto.GroupRequest, error) {
	if r.duplicate {
		return &dto.GroupRequest{RequestId: 88}, nil
	}
	return nil, gorm.ErrRecordNotFound
}
func (r eventRequests) CreateTx(context.Context, *gorm.DB, *po.GroupRequest) error {
	return r.createError
}

type eventStates struct{ repo.UserListStateRepository }

func (eventStates) LockTx(context.Context, *gorm.DB, uint64, uint32, uint64) (*frienddto.UserListState, error) {
	return &frienddto.UserListState{}, nil
}
func (eventStates) AdvanceTx(context.Context, *gorm.DB, uint64, uint32, uint64) (uint64, error) {
	return 7, nil
}

type eventPersonal struct {
	repo.UserConversationRepository
}

func (eventPersonal) GetTx(context.Context, *gorm.DB, uint64, uint64) (*dto.UserConversation, error) {
	return &dto.UserConversation{}, nil
}
func (eventPersonal) UpdateTx(context.Context, *gorm.DB, uint64, uint64, map[string]any) error {
	return nil
}

type eventSync struct {
	repo.ConversationSyncPendingRepository
}

func (eventSync) EnqueueTx(context.Context, *gorm.DB, uint64, uint64) error { return nil }

func eventTestDB(t *testing.T) (*gorm.DB, sqlmock.Sqlmock) {
	t.Helper()
	raw, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	return db, mock
}
func TestGroupRequestEventsAfterCommitAndOnlyForNewPendingRequest(t *testing.T) {
	if err := xsnowflake.NewSnowflake(32); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"new", "duplicate", "write failure", "commit failure", "publish failure"} {
		t.Run(scenario, func(t *testing.T) {
			db, mock := eventTestDB(t)
			mock.ExpectBegin()
			requests := eventRequests{duplicate: scenario == "duplicate"}
			if scenario == "write failure" {
				requests.createError = errors.New("write failed")
				mock.ExpectRollback()
			} else if scenario == "commit failure" {
				mock.ExpectCommit().WillReturnError(errors.New("commit failed"))
			} else {
				mock.ExpectCommit()
			}
			calls := 0
			s := &groupService{db: db, nowMillis: func() int64 { return 1000 }, conversations: eventConversation{}, configs: eventConfig{}, members: eventMembers{}, requests: requests, events: groupEventRecorder{send: func(targets []uint64, kind event.EventType, body proto.Message) error {
				calls++
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatalf("event published before commit: %v", err)
				}
				if len(targets) != 2 || targets[0] != 10 || targets[1] != 30 || kind != event.EventType_EVENT_TYPE_GROUP_REQUEST {
					t.Fatalf("incorrect reviewer snapshot: %v", targets)
				}
				request := body.(*event.GroupRequestEvent)
				if request.ConvId != 9 || request.ApplicantUid != 20 || request.RequestMsg != "join" {
					t.Fatalf("event=%v", request)
				}
				if scenario == "publish failure" {
					return errors.New("broker unavailable")
				}
				return nil
			}}}
			resp, err := s.sendRequest(t.Context(), &pb.SendRequestReq{Uid: 20, ConvId: 9, RequestMsg: "join"})
			if (err != nil) != (scenario == "write failure" || scenario == "commit failure") {
				t.Fatalf("response=%v error=%v", resp, err)
			}
			want := 0
			if scenario == "new" || scenario == "publish failure" {
				want = 1
			}
			if calls != want {
				t.Fatalf("events=%d want=%d", calls, want)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestRemovedMemberEventContainsCommittedVersionAndOnlyTarget(t *testing.T) {
	db, mock := eventTestDB(t)
	mock.ExpectBegin()
	mock.ExpectCommit()
	called := false
	s := &groupService{db: db, nowMillis: func() int64 { return 1000 }, conversations: eventConversation{}, members: eventMembers{remove: true}, states: eventStates{}, personal: eventPersonal{}, syncPending: eventSync{}, events: groupEventRecorder{send: func(targets []uint64, kind event.EventType, body proto.Message) error {
		called = true
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("event before commit: %v", err)
		}
		removed := body.(*event.GroupMemberRemovedEvent)
		if len(targets) != 1 || targets[0] != 20 || kind != event.EventType_EVENT_TYPE_GROUP_MEMBER_REMOVED || removed.MemberVer != 4 || removed.LeftTs != 1000 {
			t.Fatalf("targets=%v event=%v", targets, removed)
		}
		return errors.New("broker unavailable")
	}}}
	resp, err := s.removeMember(t.Context(), &pb.RemoveMemberReq{Uid: 10, ConvId: 9, TargetUid: 20})
	if err != nil || resp.Code != 0 || !called {
		t.Fatalf("committed removal failed after publish error: %v %v", resp, err)
	}
}
