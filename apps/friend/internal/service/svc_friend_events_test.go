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
	dto "lark/pkg/proto/dto_friend"
	groupdto "lark/pkg/proto/dto_group"
	event "lark/pkg/proto/pb_event"
	pb "lark/pkg/proto/pb_friend"
	"testing"
)

type friendEventConversation struct{ repo.ConversationRepository }

func (friendEventConversation) LockPrivateTx(context.Context, *gorm.DB, uint64, uint64) (*groupdto.Conversation, error) {
	return nil, gorm.ErrRecordNotFound
}

type friendEventBlocks struct{ repo.UserBlockRepository }

func (friendEventBlocks) GetTx(context.Context, *gorm.DB, uint64, uint64) (*dto.UserBlock, error) {
	return nil, gorm.ErrRecordNotFound
}

type friendEventFriends struct{ repo.FriendRepository }

func (friendEventFriends) GetTx(context.Context, *gorm.DB, uint64, uint64) (*dto.Friend, error) {
	return nil, gorm.ErrRecordNotFound
}

type friendEventRequests struct {
	repo.FriendRequestRepository
	duplicate bool
	createErr error
}

func (r friendEventRequests) PendingTx(context.Context, *gorm.DB, uint64, uint64, uint64) ([]*dto.FriendRequest, error) {
	if r.duplicate {
		return []*dto.FriendRequest{{RequestId: 88}}, nil
	}
	return nil, nil
}
func (r friendEventRequests) CreateTx(context.Context, *gorm.DB, *po.FriendRequest) error {
	return r.createErr
}

type friendEventNotifier struct {
	send func([]uint64, event.EventType, proto.Message) error
}

func (n friendEventNotifier) Send(_ context.Context, targets []uint64, _ uint64, kind event.EventType, body proto.Message) error {
	return n.send(targets, kind, body)
}
func TestFriendRequestEventAfterCommitTargetsOnlyReceiver(t *testing.T) {
	if err := xsnowflake.NewSnowflake(33); err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"new", "duplicate", "write failure", "commit failure", "publish failure"} {
		t.Run(scenario, func(t *testing.T) {
			raw, mock, err := sqlmock.New()
			if err != nil {
				t.Fatal(err)
			}
			defer raw.Close()
			db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}), &gorm.Config{SkipDefaultTransaction: true})
			if err != nil {
				t.Fatal(err)
			}
			mock.ExpectBegin()
			requests := friendEventRequests{duplicate: scenario == "duplicate"}
			if scenario == "write failure" {
				requests.createErr = errors.New("write failed")
				mock.ExpectRollback()
			} else if scenario == "commit failure" {
				mock.ExpectCommit().WillReturnError(errors.New("commit failed"))
			} else {
				mock.ExpectCommit()
			}
			calls := 0
			s := &friendService{db: db, nowMillis: func() int64 { return 1000 }, users: relationUsers{policy: constant.FriendPolicyApproval}, conversations: friendEventConversation{}, states: deleteStates{}, blocks: friendEventBlocks{}, friends: friendEventFriends{}, requests: requests, events: friendEventNotifier{send: func(targets []uint64, kind event.EventType, body proto.Message) error {
				calls++
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatalf("event before commit: %v", err)
				}
				request := body.(*event.FriendRequestEvent)
				if len(targets) != 1 || targets[0] != 20 || request.SenderUid != 10 || request.ReceiverUid != 20 || kind != event.EventType_EVENT_TYPE_FRIEND_REQUEST {
					t.Fatalf("targets=%v event=%v", targets, request)
				}
				if scenario == "publish failure" {
					return errors.New("broker unavailable")
				}
				return nil
			}}}
			resp, err := s.sendRequestOnce(t.Context(), &pb.SendRequestReq{Uid: 10, TargetUid: 20, RequestMsg: "hello"})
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
