package service

import (
	"context"
	"errors"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"lark/domain/repo"
	pb "lark/pkg/proto/pb_user"
	"testing"
)

type existenceAccounts struct {
	repo.UserAccountRepository
	count int64
	err   error
	calls int
}

func (r *existenceAccounts) CountActive(context.Context, []uint64) (int64, error) {
	r.calls++
	return r.count, r.err
}
func TestExistsInternalBoundsAndMissingAccounts(t *testing.T) {
	accounts := &existenceAccounts{count: 2}
	s := &userService{accountRepo: accounts}
	for _, uids := range [][]uint64{nil, {0}, {1, 1}, make([]uint64, 1001)} {
		if _, err := s.Exists(t.Context(), &pb.ExistsReq{Uids: uids}); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("invalid batch accepted: %v", err)
		}
	}
	if accounts.calls != 0 {
		t.Fatal("invalid input reached database")
	}
	resp, err := s.Exists(t.Context(), &pb.ExistsReq{Uids: []uint64{1, 2}})
	if err != nil || !resp.Data.AllExist {
		t.Fatalf("existing accounts: %v %v", resp, err)
	}
	accounts.count = 1
	resp, err = s.Exists(t.Context(), &pb.ExistsReq{Uids: []uint64{1, 2}})
	if err != nil || resp.Data.AllExist {
		t.Fatalf("missing account: %v %v", resp, err)
	}
	accounts.err = errors.New("database offline")
	if _, err = s.Exists(t.Context(), &pb.ExistsReq{Uids: []uint64{1}}); status.Code(err) != codes.Internal {
		t.Fatalf("database error hidden: %v", err)
	}
}
