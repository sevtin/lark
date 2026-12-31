package repo

import (
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestOutboxClaimLeasesBatchWithOneUpdate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		updated int64
	}{
		{name: "all claimed rows leased", updated: 2},
		{name: "incomplete lease fails the batch", updated: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock := userRepositoryDB(t)
			tx := repositoryTransaction(t, db, mock)
			mock.ExpectQuery("SELECT .* FROM `message_outbox` .*FOR UPDATE SKIP LOCKED").
				WithArgs(0, uint64(10), 20).
				WillReturnRows(sqlmock.NewRows([]string{"event_id"}).AddRow(30).AddRow(40))
			mock.ExpectExec(regexp.QuoteMeta("UPDATE `message_outbox` SET `attempts`=attempts+1,`available_ts`=?,`claim_token`=? WHERE event_id IN (?,?)")).
				WithArgs(uint64(60010), "lease", uint64(30), uint64(40)).
				WillReturnResult(sqlmock.NewResult(0, tc.updated))

			rows, err := NewMessageOutboxRepository(db).ClaimTx(t.Context(), tx, "lease", 10, 20)
			if tc.updated == 2 {
				if err != nil || len(rows) != 2 || rows[0].EventId != 30 || rows[1].EventId != 40 {
					t.Fatalf("claimed rows: %v %v", rows, err)
				}
			} else if err == nil || len(rows) != 0 {
				t.Fatalf("incomplete lease succeeded: %v %v", rows, err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
