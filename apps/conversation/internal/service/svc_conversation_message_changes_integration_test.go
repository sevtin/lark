package service

import (
	"context"
	"errors"
	"gorm.io/gorm"
	storetest "lark/apps/msg_store/testutil"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
	"math"
	"testing"
)

type failedChangeWrite struct{ repo.MessageChangeRepository }

func (failedChangeWrite) CreateTx(context.Context, *gorm.DB, *po.MessageChange) error {
	return errors.New("injected change write failure")
}

func TestMessageChangesShareCommitWithSourcesAndResults(t *testing.T) {
	_, _, db := listIntegrationService(t)
	if err := xsnowflake.NewSnowflake(773); err != nil {
		t.Fatal(err)
	}
	store := storetest.NewStore(db)
	ctx := t.Context()
	const convID uint64 = 900
	send := func(uuid string) *mq.MsgCommand {
		return &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Send{Send: &msg.SendReq{Uid: 42, ConvId: convID, ConvType: 2, CliMsgId: uuid, MsgType: msg.MsgType_MSG_TYPE_TEXT, Body: `{"content":"hello"}`}}}
	}
	first := send("550e8400-e29b-41d4-a716-446655440001")
	if err := store.Apply(ctx, first); err != nil {
		t.Fatal(err)
	}
	changes := repo.NewMessageChangeRepository(db)
	initial, err := changes.Page(ctx, convID, 42, 0, math.MaxUint64, math.MaxUint64, 100)
	if err != nil || len(initial) != 1 {
		t.Fatalf("initial changes %v %v", initial, err)
	}
	origin, baseline := initial[0].MsgSeq, initial[0].EventSeq
	receipt, err := store.Receipts.Get(ctx, 42, "send", first.GetSend().CliMsgId)
	if err != nil || receipt.ResultCode != 0 || receipt.MsgSeq != origin {
		t.Fatalf("durable result %+v %v", receipt, err)
	}
	if err := store.Apply(ctx, &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Recall{Recall: &msg.RecallReq{Uid: 42, ConvId: convID, MsgSeq: origin, RequestUuid: "550e8400-e29b-41d4-a716-446655440002"}}}); err != nil {
		t.Fatal(err)
	}
	recalled, err := changes.Page(ctx, convID, 42, baseline, math.MaxUint64, math.MaxUint64, 1)
	if err != nil || len(recalled) != 1 || recalled[0].MsgSeq != origin {
		t.Fatalf("recall origin %v %v", recalled, err)
	}
	continuation, err := changes.Page(ctx, convID, 42, recalled[0].EventSeq, recalled[0].MsgSeq, math.MaxUint64, 100)
	if err != nil || len(continuation) != 1 || continuation[0].MsgSeq <= origin {
		t.Fatalf("same-commit continuation %v %v", continuation, err)
	}
	if err := store.Apply(ctx, send("550e8400-e29b-41d4-a716-446655440003")); err != nil {
		t.Fatal(err)
	}
	headRows, _ := store.Heads.FindPositions(ctx, []uint64{convID})
	target := headRows[0].MsgSeq
	deletion := &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Delete{Delete: &msg.DeleteReq{Uid: 42, ConvId: convID, MsgSeq: target, RequestUuid: "550e8400-e29b-41d4-a716-446655440004"}}}
	if err := store.Apply(ctx, deletion); err != nil {
		t.Fatal(err)
	}
	own, err := changes.Page(ctx, convID, 42, headRows[0].EventSeq, math.MaxUint64, math.MaxUint64, 100)
	other, otherErr := changes.Page(ctx, convID, 43, headRows[0].EventSeq, math.MaxUint64, math.MaxUint64, 100)
	if err != nil || otherErr != nil || len(own) != 1 || own[0].OwnerUid != 42 || len(other) != 0 {
		t.Fatalf("personal scope own=%v other=%v errors=%v,%v", own, other, err, otherErr)
	}
	if err := store.Apply(ctx, deletion); err != nil {
		t.Fatal(err)
	}
	duplicate, _ := changes.Page(ctx, convID, 42, headRows[0].EventSeq, math.MaxUint64, math.MaxUint64, 100)
	if len(duplicate) != 1 {
		t.Fatal("idempotent command duplicated change")
	}
	before, _ := store.Heads.FindPositions(ctx, []uint64{convID})
	store.Changes = failedChangeWrite{}
	failed := send("550e8400-e29b-41d4-a716-446655440005")
	if err := store.Apply(ctx, failed); err == nil {
		t.Fatal("injected write failure committed")
	}
	after, _ := store.Heads.FindPositions(ctx, []uint64{convID})
	if before[0].MsgSeq != after[0].MsgSeq || before[0].EventSeq != after[0].EventSeq {
		t.Fatal("failed change write advanced source watermark")
	}
	if _, err := store.Receipts.Get(ctx, 42, "send", failed.GetSend().CliMsgId); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("failed command retained terminal receipt: %v", err)
	}
}
