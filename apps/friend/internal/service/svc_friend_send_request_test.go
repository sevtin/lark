package service

import (
	"context"
	"errors"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"google.golang.org/protobuf/proto"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_friend"
	event "lark/pkg/proto/pb_event"
	pb "lark/pkg/proto/pb_friend"
)

type requestFriends struct {
	repo.FriendRepository
	reverse *dto.Friend
	err     error
}

func (r requestFriends) GetTx(_ context.Context, _ *gorm.DB, uid uint64, _ uint64) (*dto.Friend, error) {
	if uid == 10 {
		return &dto.Friend{ConvId: 9}, nil
	}
	return r.reverse, r.err
}

func TestSendRequestWithOneWayFriendship(t *testing.T) {
	if err := xsnowflake.NewSnowflake(33); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []struct {
		name     string
		reverse  *dto.Friend
		err      error
		conflict bool
	}{
		{name: "deleted reverse", reverse: &dto.Friend{DeletedTs: 1}},
		{name: "missing reverse", err: gorm.ErrRecordNotFound},
		{name: "mutual friendship", reverse: &dto.Friend{}, conflict: true},
		{name: "reverse query failure", err: errors.New("database unavailable")},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			raw, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{SkipDefaultTransaction: true})
			if err != nil {
				t.Fatal(err)
			}
			queryFailure := scenario.err != nil && !errors.Is(scenario.err, gorm.ErrRecordNotFound)
			mock.ExpectBegin()
			if scenario.conflict || queryFailure {
				mock.ExpectRollback()
			} else {
				mock.ExpectCommit()
			}
			events := 0
			s := &friendService{
				db: db, nowMillis: func() int64 { return 1000 },
				users:         relationUsers{policy: constant.FriendPolicyApproval},
				conversations: friendEventConversation{}, states: deleteStates{}, blocks: friendEventBlocks{},
				friends: requestFriends{reverse: scenario.reverse, err: scenario.err}, requests: friendEventRequests{},
				events: friendEventNotifier{send: func(targets []uint64, kind event.EventType, body proto.Message) error {
					events++
					if len(targets) != 1 || targets[0] != 20 || kind != event.EventType_EVENT_TYPE_FRIEND_REQUEST {
						t.Fatalf("unexpected event targets=%v kind=%v", targets, kind)
					}
					return nil
				}},
			}
			resp, err := s.sendRequestOnce(t.Context(), &pb.SendRequestReq{Uid: 10, TargetUid: 20})
			if queryFailure {
				if err == nil {
					t.Fatal("expected reverse query failure")
				}
			} else if err != nil {
				t.Fatal(err)
			} else if scenario.conflict {
				if resp.Code != constant.FRIEND_RESULT_CONFLICT {
					t.Fatalf("expected conflict: %v", resp)
				}
			} else if resp.Code != 0 || resp.Data == nil || resp.Data.Status != constant.SocialRequestPending {
				t.Fatalf("expected pending request: %v", resp)
			}
			expectedEvents := 1
			if scenario.conflict || queryFailure {
				expectedEvents = 0
			}
			if events != expectedEvents {
				t.Fatalf("events=%d want=%d", events, expectedEvents)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
