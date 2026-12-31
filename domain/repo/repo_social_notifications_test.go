package repo

import (
	"errors"
	"github.com/DATA-DOG/go-sqlmock"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	"testing"
)

func TestReviewerSnapshotRequiresTransactionAndFiltersActiveApprovalRights(t *testing.T) {
	db, mock := userRepositoryDB(t)
	members := NewConversationMemberRepository(db)
	if _, err := members.ApprovalUIDsTx(t.Context(), nil, 9); !errors.Is(err, xmysql.ErrNoTransaction) {
		t.Fatalf("nil tx=%v", err)
	}
	mock.ExpectBegin()
	tx := db.Begin()
	mock.ExpectQuery("SELECT member_uid FROM `conversation_member` WHERE conv_id=\\? AND member_status=\\? AND \\(role=\\? OR \\(role=\\? AND admin_rights & \\? <> 0\\)\\) ORDER BY member_uid").WithArgs(9, constant.ConversationMemberActive, constant.ConversationRoleOwner, constant.ConversationRoleAdmin, constant.ConversationAdminInvite).WillReturnRows(sqlmock.NewRows([]string{"member_uid"}).AddRow(10).AddRow(30))
	got, err := members.ApprovalUIDsTx(t.Context(), tx, 9)
	if err != nil || len(got) != 2 {
		t.Fatalf("reviewers=%v error=%v", got, err)
	}
	mock.ExpectRollback()
	_ = tx.Rollback()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
func TestGroupRequestListsScopeApplicantAndNeverTreatEmptyGroupsAsBroadcast(t *testing.T) {
	db, mock := userRepositoryDB(t)
	requests := NewGroupRequestRepository(db)
	got, err := requests.ListForGroups(t.Context(), nil, true, 0, 50, 1000)
	if err != nil || len(got) != 0 {
		t.Fatalf("empty group scope=%v %v", got, err)
	}
	mock.ExpectQuery("SELECT request_id,conv_id,applicant_uid,request_msg,status,handler_uid,handle_msg,handled_ts,expires_ts,created_ts,updated_ts,deleted_ts FROM `group_request` WHERE applicant_uid=\\? AND \\(request_id>\\? AND deleted_ts=0\\) AND \\(status=\\? AND \\(expires_ts=0 OR expires_ts>\\?\\)\\) ORDER BY request_id LIMIT \\?").WithArgs(20, 0, constant.SocialRequestPending, 1000, 51).WillReturnRows(sqlmock.NewRows([]string{"request_id", "conv_id", "applicant_uid"}).AddRow(7, 9, 20))
	got, err = requests.ListForApplicant(t.Context(), 20, 0, true, 0, 50, 1000)
	if err != nil || len(got) != 1 || got[0].ApplicantUid != 20 {
		t.Fatalf("own requests=%v error=%v", got, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
