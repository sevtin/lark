package repo

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/plugin/dbresolver"
)

func TestCurrentStateRepositoriesUsePrimary(t *testing.T) {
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

	testDisplayReads(t, db, replicaMock)
	testUserRouting(t, db, primaryMock)
	testGroupAndMessageRouting(t, db, primaryMock)
	testConversationRouting(t, db, primaryMock)

	primaryMock.ExpectQuery("FROM `friend`").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(2))
	mutual, err := NewFriendRepository(db).IsMutual(t.Context(), 42, 43)
	if err != nil || !mutual {
		t.Fatalf("friendship = %t, %v", mutual, err)
	}
	primaryMock.ExpectQuery("FROM `conversation_member`").WillReturnRows(
		sqlmock.NewRows([]string{"member_uid"}).AddRow(42),
	)
	member, err := NewConversationMemberRepository(db).Get(t.Context(), 9, 42)
	if err != nil || member.MemberUid != 42 {
		t.Fatalf("membership = %v, %v", member, err)
	}
	primaryMock.ExpectQuery("FROM `conversation_sync_clock`").WillReturnRows(
		sqlmock.NewRows([]string{"state_id", "revision"}).AddRow(1, 7),
	)
	position, err := NewConversationSyncClockRepository(db).Read(t.Context())
	if err != nil || position.Revision != 7 {
		t.Fatalf("sync clock = %v, %v", position, err)
	}
	primaryMock.ExpectQuery("FROM `conversation_sync_change`").WillReturnRows(
		sqlmock.NewRows([]string{"uid", "conv_id", "revision"}).AddRow(42, 9, 7),
	)
	changes, err := NewConversationSyncChangeRepository(db).Page(t.Context(), 42, 1, 7, 0, 0, 0, 10)
	if err != nil || len(changes) != 1 || changes[0].ConvId != 9 {
		t.Fatalf("sync changes = %v, %v", changes, err)
	}
	primaryMock.ExpectQuery("FROM `message`").WillReturnRows(
		sqlmock.NewRows([]string{"conv_id", "msg_seq"}).AddRow(9, 5),
	)
	metadata, err := NewMessageRepository(db).HistoryMetadata(t.Context(), 9, 0, 0, false, 10)
	if err != nil || len(metadata) != 1 || metadata[0].MsgSeq != 5 {
		t.Fatalf("history metadata = %v, %v", metadata, err)
	}
	primaryMock.ExpectQuery("FROM `message_user_rule`").WillReturnRows(
		sqlmock.NewRows([]string{"conv_id", "msg_seq", "uid"}).AddRow(9, 5, 42),
	)
	audience, err := NewMessageUserRuleRepository(db).List(t.Context(), 9, 5)
	if err != nil || len(audience) != 1 || audience[0].Uid != 42 {
		t.Fatalf("delivery audience = %v, %v", audience, err)
	}
	primaryMock.ExpectQuery("FROM `message_user_delete`").WillReturnRows(sqlmock.NewRows([]string{"count"}).AddRow(1))
	deleted, err := NewMessageUserDeleteRepository(db).Exists(t.Context(), 9, 5, 42)
	if err != nil || !deleted {
		t.Fatalf("personal deletion = %t, %v", deleted, err)
	}
	if err := primaryMock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	if err := replicaMock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestDisplayReadsWithoutReplica(t *testing.T) {
	db, primary := userRepositoryDB(t)
	testDisplayReads(t, db, primary)
}

func testDisplayReads(t *testing.T, db *gorm.DB, reader sqlmock.Sqlmock) {
	t.Helper()
	reader.ExpectQuery("FROM `user_account`").WillReturnRows(
		sqlmock.NewRows([]string{"account_id"}).AddRow("alice"),
	)
	identity, err := NewUserAccountRepository(db).Identity(t.Context(), 42)
	if err != nil || identity.AccountId != "alice" {
		t.Fatalf("identity = %v, %v", identity, err)
	}
	reader.ExpectQuery("FROM `group_config`").WillReturnRows(
		sqlmock.NewRows([]string{"conv_id"}).AddRow(9),
	)
	publicIDs, err := NewGroupConfigRepository(db).SearchIDs(t.Context(), 0, 10)
	if err != nil || len(publicIDs) != 1 || publicIDs[0] != 9 {
		t.Fatalf("publicIDs = %v, %v", publicIDs, err)
	}
	reader.ExpectQuery("FROM `conversation`").WillReturnRows(
		sqlmock.NewRows([]string{"conv_id", "conv_name"}).AddRow(9, "group"),
	)
	card, err := NewConversationRepository(db).GroupCard(t.Context(), 9)
	if err != nil || card.ConvName != "group" {
		t.Fatalf("group card = %v, %v", card, err)
	}
	reader.ExpectQuery("FROM `group_request`").WillReturnRows(
		sqlmock.NewRows([]string{"request_id"}).AddRow(7),
	)
	pending, err := NewGroupRequestRepository(db).HasPending(t.Context(), 9, 42, 100)
	if err != nil || !pending {
		t.Fatalf("pending = %t, %v", pending, err)
	}
}

func testUserRouting(t *testing.T, db *gorm.DB, primaryMock sqlmock.Sqlmock) {
	primaryMock.ExpectQuery("FROM `user_account`").WillReturnRows(
		sqlmock.NewRows([]string{"uid"}).AddRow(42),
	)
	account, err := NewUserAccountRepository(db).Find(t.Context(), "", "", "alice")
	if err != nil || account.Uid != 42 {
		t.Fatalf("account = %v, %v", account, err)
	}
	primaryMock.ExpectQuery("FROM `user_account`").WillReturnRows(
		sqlmock.NewRows([]string{"count"}).AddRow(1),
	)
	active, err := NewUserAccountRepository(db).CountActive(t.Context(), []uint64{42})
	if err != nil || active != 1 {
		t.Fatalf("active = %v, %v", active, err)
	}
	primaryMock.ExpectQuery("FROM `user_config`").WillReturnRows(
		sqlmock.NewRows([]string{"allow_phone_search"}).AddRow(false),
	)
	policy, err := NewUserConfigRepository(db).SearchPolicy(t.Context(), 42)
	if err != nil || policy.AllowPhoneSearch {
		t.Fatalf("policy = %v, %v", policy, err)
	}
	primaryMock.ExpectQuery("FROM `user_session`").WillReturnRows(
		sqlmock.NewRows([]string{"session_id"}).AddRow(7),
	)
	session, err := NewUserSessionRepository(db).FindRefresh(t.Context(), "digest", 100)
	if err != nil || session.SessionId != 7 {
		t.Fatalf("session = %v, %v", session, err)
	}
}

func testGroupAndMessageRouting(t *testing.T, db *gorm.DB, primaryMock sqlmock.Sqlmock) {
	primaryMock.ExpectQuery("FROM `conversation_member`").WillReturnRows(
		sqlmock.NewRows([]string{"member_uid", "admin_rights"}).AddRow(42, 1),
	)
	member, err := NewConversationMemberRepository(db).CardMembership(t.Context(), 9, 42)
	if err != nil || member.MemberUid != 42 || member.AdminRights != 1 {
		t.Fatalf("card membership = %v, %v", member, err)
	}
	primaryMock.ExpectQuery("FROM `group_config`").WillReturnRows(
		sqlmock.NewRows([]string{"conv_id"}).AddRow(9),
	)
	cfg, err := NewGroupConfigRepository(db).Get(t.Context(), 9)
	if err != nil || cfg.ConvId != 9 {
		t.Fatalf("group policy = %v, %v", cfg, err)
	}
	primaryMock.ExpectQuery("FROM `conversation_member`").WillReturnRows(
		sqlmock.NewRows([]string{"conv_id"}).AddRow(9),
	)
	groups, err := NewConversationMemberRepository(db).ApprovalGroups(t.Context(), 42)
	if err != nil || len(groups) != 1 || groups[0] != 9 {
		t.Fatalf("groups = %v, %v", groups, err)
	}
	primaryMock.ExpectQuery("FROM `message_commit_head`").WillReturnRows(
		sqlmock.NewRows([]string{"msg_seq"}).AddRow(5),
	)
	committed, err := NewMessageCommitHeadRepository(db).CommittedSeq(t.Context(), 9)
	if err != nil || committed != 5 {
		t.Fatalf("committed = %v, %v", committed, err)
	}
	primaryMock.ExpectQuery("FROM `message_request_receipt`").WillReturnRows(
		sqlmock.NewRows([]string{"msg_seq"}).AddRow(5),
	)
	receipt, err := NewMessageRequestReceiptRepository(db).Get(t.Context(), 42, "send", "request")
	if err != nil || receipt.MsgSeq != 5 {
		t.Fatalf("receipt = %v, %v", receipt, err)
	}
}

func testConversationRouting(t *testing.T, db *gorm.DB, primary sqlmock.Sqlmock) {
	ctx := t.Context()
	ids := []uint64{9}
	shared := NewConversationRepository(db)
	personal := NewUserConversationRepository(db)
	messages := NewMessageRepository(db)
	primary.ExpectQuery("FROM `conversation`").WillReturnRows(sqlmock.NewRows([]string{"conv_id"}))
	if _, err := shared.FindVersions(ctx, ids); err != nil {
		t.Fatal(err)
	}
	primary.ExpectQuery("FROM `conversation`").WillReturnRows(sqlmock.NewRows([]string{"conv_id"}))
	if _, err := shared.FindListInfo(ctx, ids); err != nil {
		t.Fatal(err)
	}
	primary.ExpectQuery("FROM `conversation`").WillReturnRows(sqlmock.NewRows([]string{"conv_id"}))
	if _, err := shared.FindProjectionInfo(ctx, ids); err != nil {
		t.Fatal(err)
	}
	primary.ExpectQuery("FROM `user_conversation`").WillReturnRows(sqlmock.NewRows([]string{"conv_id"}))
	if _, err := personal.FindVersions(ctx, 42, ids); err != nil {
		t.Fatal(err)
	}
	primary.ExpectQuery("FROM `user_conversation`").WillReturnRows(sqlmock.NewRows([]string{"conv_id"}))
	if _, err := personal.FindListSettings(ctx, 42, ids); err != nil {
		t.Fatal(err)
	}
	primary.ExpectQuery("FROM `user_conversation`").WillReturnRows(sqlmock.NewRows([]string{"conv_id"}))
	if _, err := personal.FindProjectionSettings(ctx, 42, ids); err != nil {
		t.Fatal(err)
	}
	primary.ExpectQuery("FROM `message`").WillReturnRows(sqlmock.NewRows([]string{"conv_id"}))
	if _, err := messages.ListMetadata(ctx, 9, 0, 0, 5, 10); err != nil {
		t.Fatal(err)
	}
	primary.ExpectQuery("FROM `message`").WillReturnRows(sqlmock.NewRows([]string{"conv_id"}))
	if _, err := messages.FindListMetadata(ctx, 9, []uint64{5}); err != nil {
		t.Fatal(err)
	}
	primary.ExpectQuery("FROM `message`").WillReturnRows(sqlmock.NewRows([]string{"conv_id"}))
	if _, err := messages.FindListMessages(ctx, 42, map[uint64]uint64{9: 5}); err != nil {
		t.Fatal(err)
	}
}
