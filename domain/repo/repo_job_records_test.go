package repo

import (
	"errors"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"

	"lark/domain/po"
)

func TestJobRecordFinish(t *testing.T) {
	failure := errors.New("write failure")
	for _, tc := range []struct {
		name  string
		rows  int64
		dbErr error
		want  error
	}{
		{name: "success", rows: 1},
		{name: "not running", want: ErrNotFound},
		{name: "database failure", dbErr: failure, want: failure},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := userRepositoryDB(t)
			r := NewJobRecordRepository(db)
			end := time.Now()
			expect := mock.ExpectExec(regexp.QuoteMeta("UPDATE `job_records` SET `exec_status`=?,`finished_at`=?,`result_msg`=?,`updated_ts`=? WHERE id = ? AND exec_status = ? AND deleted_ts = 0")).
				WithArgs(po.JobRunSuccess, end, "", end.UnixMilli(), int64(3), po.JobRunRunning)
			if tc.dbErr != nil {
				expect.WillReturnError(tc.dbErr)
			} else {
				expect.WillReturnResult(sqlmock.NewResult(0, tc.rows))
			}
			err := r.Finish(t.Context(), 3, po.JobRunSuccess, "", end)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}
