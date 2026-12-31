package service

import (
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"

	"lark/domain/repo"
	"lark/pkg/common/xjwt"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_user"
)

func TestRefreshTokenExpiringWhileWaitingForLock(t *testing.T) {
	pool, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: pool, SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	hash := xjwt.Hash("old-token")
	mock.ExpectQuery("SELECT .+ FROM `user_session` WHERE refresh_token_hash = .+").
		WithArgs(hash, int64(999), 1).
		WillReturnRows(sqlmock.NewRows([]string{"uid", "session_id", "token_ver"}).AddRow(42, 7, 1))
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT .+ FROM `user_account` .+ FOR UPDATE").
		WillReturnRows(sqlmock.NewRows([]string{"uid"}).AddRow(42))
	mock.ExpectQuery("SELECT .+ FROM `user_account` .+").
		WillReturnRows(sqlmock.NewRows([]string{"user_status"}).AddRow(0))
	mock.ExpectQuery("SELECT .+ FROM `user_session` WHERE uid = .+").
		WillReturnRows(sqlmock.NewRows([]string{"token_ver", "refresh_token_hash", "expires_ts"}).AddRow(1, hash, 1000))
	mock.ExpectRollback()

	now := int64(998)
	s := &userService{
		db: db, accountRepo: repo.NewUserAccountRepository(db), sessionRepo: repo.NewUserSessionRepository(db),
		nowMillis: func() int64 {
			now++
			return now
		},
	}
	resp, err := s.RefreshToken(t.Context(), &pb.RefreshTokenReq{RefreshToken: "old-token"})
	if err != nil || resp.GetCode() != constant.USER_RESULT_UNAUTHORIZED || resp.GetData() != nil {
		t.Fatalf("expected expiry at the locked recheck, got code %d and error %v", resp.GetCode(), err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
