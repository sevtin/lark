package repo

import (
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"google.golang.org/protobuf/proto"

	pb "lark/pkg/proto/pb_user"
)

func TestProfileQueryDTOIsReturnedThroughGRPCData(t *testing.T) {
	db, mock := userRepositoryDB(t)
	query := "SELECT `uid`,`nickname`,`bio`,`first_name`,`last_name`,`gender`,COALESCE(DATE_FORMAT(birth_date, '%Y-%m-%d'), '') AS birth_date,`city_id`,`timezone`,`avatar_small`,`avatar_medium`,`avatar_large` FROM `user_profile` WHERE uid = ? AND deleted_ts = 0 LIMIT ?"
	mock.ExpectQuery(regexp.QuoteMeta(query)).WithArgs(int64(42), 1).
		WillReturnRows(sqlmock.NewRows([]string{"uid", "nickname", "birth_date", "gender"}).AddRow(42, "Alice", "2000-01-01", 0))
	result, err := NewUserProfileRepository(db).Get(t.Context(), 42)
	if err != nil {
		t.Fatal(err)
	}
	// The exact same query object is the response Data; no PO-to-proto copy.
	response := &pb.DetailResp{Msg: "success", Data: result}
	wire, err := proto.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var decoded pb.DetailResp
	if err := proto.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.GetData().GetNickname() != "Alice" || decoded.GetData().GetBirthDate() != "2000-01-01" {
		t.Fatalf("query DTO did not survive RPC transport: %v", &decoded)
	}
}

func TestProfilePartialUpdateDoesNotReadOrWriteOtherFields(t *testing.T) {
	db, mock := userRepositoryDB(t)
	tx := repositoryTransaction(t, db, mock)
	mock.ExpectExec(regexp.QuoteMeta("UPDATE `user_profile` SET `bio`=?,`gender`=?,`updated_ts`=? WHERE uid = ? AND deleted_ts = 0")).
		WithArgs("", 0, int64(10), int64(42)).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := NewUserProfileRepository(db).UpdateTx(t.Context(), tx, 42, map[string]any{
		"bio": "", "gender": 0, "updated_ts": int64(10),
	}); err != nil {
		t.Fatal(err)
	}
}

func TestFindDisplayProjectsOnlyPublicColumns(t *testing.T) {
	db, mock := userRepositoryDB(t)
	repository := NewUserProfileRepository(db)
	rows, err := repository.FindDisplay(t.Context(), nil)
	if err != nil || len(rows) != 0 {
		t.Fatalf("empty input: %v, %v", rows, err)
	}
	mock.ExpectQuery(regexp.QuoteMeta("SELECT `uid`,`nickname`,`avatar_small` FROM `user_profile` WHERE uid IN (?,?) AND deleted_ts = 0")).
		WithArgs(int64(42), int64(43)).WillReturnRows(sqlmock.NewRows([]string{"uid", "nickname", "avatar_small"}).AddRow(42, "公开昵称", "avatar"))
	rows, err = repository.FindDisplay(t.Context(), []int64{42, 43})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Uid != 42 || rows[0].Nickname != "公开昵称" || rows[0].AvatarSmall != "avatar" {
		t.Fatalf("unexpected public profiles: %v", rows)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
