package repo

import (
	"errors"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/gorm"
)

func TestConversationListInfoSelectsOnlyListFields(t *testing.T) {
	db, mock := userRepositoryDB(t)
	query := "SELECT conv_id,conv_type,conv_status,permissions,avatar,conv_name,clear_seq,member_count,member_ver FROM `conversation` WHERE conv_id=? AND deleted_ts=0 LIMIT ?"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(9, 1).
		WillReturnRows(sqlmock.NewRows([]string{"conv_id", "conv_type", "conv_status", "permissions", "avatar", "conv_name", "clear_seq", "member_count", "member_ver"}).AddRow(9, 2, 0, 3, "avatar", "group", 12, 4, 7))
	row, err := NewConversationRepository(db).ListInfo(t.Context(), 9)
	if err != nil || row.ConvId != 9 || row.ConvName != "group" || row.ClearSeq != 12 || row.MemberVer != 7 {
		t.Fatalf("list projection: row=%v error=%v", row, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(9, 1).
		WillReturnRows(sqlmock.NewRows([]string{"conv_id"}))
	if _, err := NewConversationRepository(db).ListInfo(t.Context(), 9); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing conversation was not preserved: %v", err)
	}
}

func TestConversationListSettingsRetainsOwnerAndVisibility(t *testing.T) {
	db, mock := userRepositoryDB(t)
	query := "SELECT uid,conv_id,conv_type,group_ver,removed_ts,remark,member_status,role,min_visible_seq,clear_seq,state_ver,unread_mark,mute_until_ts,folder_id,pinned_order,hidden_seq,deleted_ts FROM `user_conversation` WHERE uid=? AND conv_id=? LIMIT ?"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(42, 9, 1).
		WillReturnRows(sqlmock.NewRows([]string{"uid", "conv_id", "remark", "clear_seq", "hidden_seq", "deleted_ts", "state_ver"}).AddRow(42, 9, "friend", 12, 15, 123, 7))
	row, err := NewUserConversationRepository(db).ListSettings(t.Context(), 42, 9)
	if err != nil || row.Uid != 42 || row.ConvId != 9 || row.Remark != "friend" || row.ClearSeq != 12 || row.HiddenSeq != 15 || row.DeletedTs != 123 || row.StateVer != 7 {
		t.Fatalf("personal projection lost owner/visibility: row=%v error=%v", row, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(43, 9, 1).
		WillReturnRows(sqlmock.NewRows([]string{"uid", "conv_id"}))
	if _, err := NewUserConversationRepository(db).ListSettings(t.Context(), 43, 9); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing owner projection was not preserved: %v", err)
	}
}

func TestBatchListQueriesKeepOwnerMembershipAndDeletionFilters(t *testing.T) {
	db, mock := userRepositoryDB(t)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT `conv_id` FROM user_conversation USE INDEX (idx_user_list_versions) WHERE uid=? AND conv_id>? AND member_status=0 AND removed_ts=0 ORDER BY conv_id LIMIT ?")).WithArgs(42, 7, 500).
		WillReturnRows(sqlmock.NewRows([]string{"conv_id"}).AddRow(9))
	ids, err := NewUserConversationRepository(db).ListIDs(t.Context(), 42, 7, 500)
	if err != nil || len(ids) != 1 || ids[0] != 9 {
		t.Fatalf("owner keyset: %v %v", ids, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT uid,conv_id,conv_type,group_ver,removed_ts,remark,member_status,role,min_visible_seq,clear_seq,state_ver,unread_mark,mute_until_ts,folder_id,pinned_order,hidden_seq,deleted_ts FROM `user_conversation` WHERE uid=? AND conv_id IN (?,?) AND member_status=0 AND removed_ts=0")).WithArgs(42, 9, 10).
		WillReturnRows(sqlmock.NewRows([]string{"uid", "conv_id", "clear_seq", "deleted_ts"}).AddRow(42, 9, 7, 123))
	settings, err := NewUserConversationRepository(db).FindListSettings(t.Context(), 42, []uint64{9, 10})
	if err != nil || len(settings) != 1 || settings[0].ClearSeq != 7 || settings[0].DeletedTs != 123 {
		t.Fatalf("batch visibility: %v %v", settings, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT conv_id,conv_type,conv_status,permissions,avatar,conv_name,clear_seq,member_count,member_ver FROM `conversation` WHERE conv_id IN (?,?) AND deleted_ts=0")).WithArgs(9, 10).
		WillReturnRows(sqlmock.NewRows([]string{"conv_id", "member_ver"}).AddRow(9, 7))
	info, err := NewConversationRepository(db).FindListInfo(t.Context(), []uint64{9, 10})
	if err != nil || len(info) != 1 || info[0].MemberVer != 7 {
		t.Fatalf("batch metadata: %v %v", info, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
