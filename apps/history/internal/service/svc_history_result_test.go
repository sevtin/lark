package service

import (
	"context"
	"gorm.io/gorm"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_history"
	"testing"
)

type resultReceiptStub struct {
	repo.MessageRequestReceiptRepository
	uid uint64
	row *po.MessageRequestReceipt
	err error
}

func (r *resultReceiptStub) Get(_ context.Context, uid uint64, _ string, _ string) (*po.MessageRequestReceipt, error) {
	r.uid = uid
	return r.row, r.err
}
func TestCommandResultUnknownTerminalAndOwnership(t *testing.T) {
	s := fixture()
	receipts := &resultReceiptStub{err: gorm.ErrRecordNotFound}
	s.dependencies.Receipts = receipts
	req := &pb.ResultReq{Uid: 7, ConvId: 2, Operation: "send", RequestUuid: "request", ExpectedServerEpoch: "test"}
	response, err := s.Result(t.Context(), req)
	if err != nil || response.Data.State != pb.CommandResultState_COMMAND_RESULT_UNKNOWN || receipts.uid != 7 {
		t.Fatalf("unknown %v %v", response, err)
	}
	receipts.err = nil
	receipts.row = &po.MessageRequestReceipt{ConvId: 2, ResultCode: 2409, ResultMsg: "version conflict"}
	response, err = s.Result(t.Context(), req)
	if err != nil || response.Data.State != pb.CommandResultState_COMMAND_RESULT_REJECTED || response.Data.ResultCode != 2409 {
		t.Fatalf("rejection %v %v", response, err)
	}
	req.ConvId = 3
	response, err = s.Result(t.Context(), req)
	if err != nil || response.Code != constant.MSG_RESULT_CONFLICT || response.Data != nil {
		t.Fatalf("foreign conversation %v %v", response, err)
	}
	req.ExpectedServerEpoch = "replaced"
	response, err = s.Result(t.Context(), req)
	if err != nil || response.Code != constant.MSG_RESULT_EPOCH_CHANGED {
		t.Fatalf("epoch %v %v", response, err)
	}
}
