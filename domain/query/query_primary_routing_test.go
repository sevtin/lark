package query

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/plugin/dbresolver"

	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_history"
)

func TestCurrentStateQueriesUsePrimary(t *testing.T) {
	primary, primaryMock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer primary.Close()
	replica, replicaMock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer replica.Close()
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: primary, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Use(dbresolver.Register(dbresolver.Config{Replicas: []gorm.Dialector{
		mysql.New(mysql.Config{Conn: replica, SkipInitializeWithVersion: true}),
	}})); err != nil {
		t.Fatal(err)
	}

	counts := NewMessageCountQuery(db)
	for _, versionsOnly := range []bool{true, false} {
		primaryMock.ExpectQuery("FROM service_state s").WillReturnRows(
			sqlmock.NewRows([]string{"epoch", "conv_id", "msg_seq"}).AddRow("current", 9, 5),
		)
		data, err := counts.Positions(t.Context(), 42, []uint64{9}, versionsOnly)
		if err != nil || data.Epoch != "current" || len(data.Heads) != 1 || data.Heads[0].MsgSeq != 5 {
			t.Fatalf("positions (versionsOnly=%t) = %v, %v", versionsOnly, data, err)
		}
	}
	primaryMock.ExpectQuery("FROM message m").WillReturnRows(
		sqlmock.NewRows([]string{"pos", "remaining"}).AddRow(0, 2),
	)
	bases, err := counts.Bases(t.Context(), 42, []*pb.MessageCountBoundary{
		{ConvId: 9, Lower: 2, High: 5, TotalMsgCount: 4},
	})
	if err != nil || len(bases) != 1 || bases[0] != 2 {
		t.Fatalf("count bases = %v, %v", bases, err)
	}
	primaryMock.ExpectQuery("FROM conversation AS c").WillReturnRows(
		sqlmock.NewRows([]string{"conv_id", "conv_type", "member_uid"}).AddRow(9, 1, 42),
	)
	access, err := NewPrivateAccessQuery(db).Get(t.Context(), 9, 42)
	if err != nil || access.MemberUid != 42 {
		t.Fatalf("private access = %v, %v", access, err)
	}
	primaryMock.ExpectQuery("FROM conversation_sync_change AS c").WillReturnRows(
		sqlmock.NewRows([]string{"uid", "conv_id", "revision"}).AddRow(42, 9, 2),
	)
	changes, err := NewConversationSyncQuery(db).Page(t.Context(), 42, 1, 2, 0, 0, 0, 10)
	if err != nil || len(changes) != 1 || changes[0].ConvId != 9 {
		t.Fatalf("sync changes = %v, %v", changes, err)
	}
	primaryMock.ExpectQuery("FROM service_state s").WillReturnRows(
		sqlmock.NewRows([]string{"epoch", "msg_seq", "event_seq"}).AddRow("test-epoch", 5, 7),
	)
	position, err := NewHistoryPositionQuery(db).Current(t.Context(), 9)
	if err != nil || position.MsgSeq != 5 || position.EventSeq != 7 {
		t.Fatalf("history position = %v, %v", position, err)
	}
	primaryMock.ExpectQuery("FROM message AS m").WillReturnRows(
		sqlmock.NewRows([]string{"conv_id", "msg_seq", "deleted"}).AddRow(9, 5, true),
	)
	candidates, err := NewMessagePreviewQuery(db).Candidates(t.Context(), 42, []*dto.MessagePosition{{ConvId: 9, MsgSeq: 5}})
	if err != nil || len(candidates) != 1 || !candidates[0].Deleted {
		t.Fatalf("preview candidates = %v, %v", candidates, err)
	}
	if err := primaryMock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if err := replicaMock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
