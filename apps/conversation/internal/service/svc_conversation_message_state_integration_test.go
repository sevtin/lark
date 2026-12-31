package service

import (
	"fmt"
	"testing"

	"gorm.io/gorm"

	storetest "lark/apps/msg_store/testutil"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func TestMessagePersonalStateAndSparseWrites(t *testing.T) {
	_, _, db := listIntegrationService(t)
	ctx := t.Context()
	// convID, readerUID 分别是消息状态集成测试使用的会话 ID 和阅读者 UID。
	const convID, readerUID = uint64(42), uint64(10)
	heads := repo.NewMessageCommitHeadRepository(db)
	reads := repo.NewMessageReadStateRepository(db)
	rules := repo.NewMessageUserRuleRepository(db)

	run := func(write func(tx *gorm.DB), commit bool) {
		t.Helper()
		tx, err := xmysql.BeginTx(ctx, db)
		if err != nil {
			t.Fatal(err)
		}
		defer xmysql.Rollback(tx)
		if _, err := heads.LockTx(ctx, tx, convID); err != nil {
			t.Fatal(err)
		}
		write(tx)
		if commit {
			if err := xmysql.Commit(tx); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := xsnowflake.NewSnowflake(75); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO message_commit_head(conv_id,msg_seq) VALUES (?,12)", convID).Error; err != nil {
		t.Fatal(err)
	}
	store := storetest.NewStore(db)
	step := 0
	assertRead := func(seq uint64, wantSeq uint64, wantVersion uint64, wantDeletes bool) {
		t.Helper()
		step++
		req := &pb.MarkReadReq{ConvId: convID, Uid: int64(readerUID), ReadSeq: seq,
			RequestUuid: fmt.Sprintf("00000000-0000-4000-8000-%012d", step)}
		cmd := &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_MarkRead{MarkRead: req}}
		if err := store.Apply(ctx, cmd); err != nil {
			t.Fatal(err)
		}
		data, err := store.Counts.Positions(ctx, readerUID, []uint64{convID}, true)
		rows := data.GetReads()
		if err != nil || len(rows) != 1 || rows[0].ReadSeq != wantSeq || rows[0].StateVer != wantVersion || rows[0].HasDeletes != wantDeletes {
			t.Fatalf("advance %d: stored position=%v err=%v", seq, rows, err)
		}
	}
	assertRead(8, 8, 1, false)
	assertRead(8, 8, 1, false)
	assertRead(3, 8, 1, false)
	run(func(tx *gorm.DB) {
		if err := reads.RecordDeleteTx(ctx, tx, convID, readerUID, 1, false); err != nil {
			t.Fatal(err)
		}
	}, true)
	assertRead(3, 8, 2, true)
	assertRead(12, 12, 3, true)

	// audienceSize 是可见名单集成测试写入的用户数。
	const audienceSize = 101
	uids := make([]uint64, audienceSize)
	audience := make([]po.MessageUserRule, audienceSize)
	pointers := make([]po.MessageReadState, audienceSize)
	for i := range uids {
		uid := uint64(i + 1)
		uids[i] = uid
		audience[i] = po.MessageUserRule{ConvId: convID, MsgSeq: 20, Uid: uid}
		pointers[i] = po.MessageReadState{ConvId: convID, Uid: uid, PreviewMsgSeq: 20, PreviewVisibleFromSeq: 20, PreviewSrvTs: 30}
	}
	writeAudience := func(tx *gorm.DB) {
		if err := rules.CreateManyTx(ctx, tx, audience); err != nil {
			t.Fatal(err)
		}
		if err := reads.AppendPreviewsTx(ctx, tx, pointers); err != nil {
			t.Fatal(err)
		}
	}
	run(writeAudience, false)
	rolledBack, err := store.Counts.Positions(ctx, readerUID, []uint64{convID}, false)
	if err != nil || len(rolledBack.GetPointers()) != 0 {
		t.Fatalf("rolled back previews: %v %v", rolledBack, err)
	}
	rows, err := rules.List(ctx, convID, 20)
	if err != nil || len(rows) != 0 {
		t.Fatalf("rolled back audience=%v err=%v", rows, err)
	}
	run(writeAudience, true)
	rows, err = rules.List(ctx, convID, 20)
	if err != nil || len(rows) != audienceSize {
		t.Fatalf("committed audience size=%d err=%v", len(rows), err)
	}
	run(func(tx *gorm.DB) {
		if err := reads.AppendPreviewsTx(ctx, tx, []po.MessageReadState{{
			ConvId: convID, Uid: readerUID, PreviewMsgSeq: 21, PreviewVisibleFromSeq: 21, PreviewSrvTs: 40,
		}}); err != nil {
			t.Fatal(err)
		}
		if err := reads.ReplaceRecalledPreviewTx(ctx, tx, convID, uids, 20, 22, 50); err != nil {
			t.Fatal(err)
		}
	}, true)
	for _, check := range []struct{ uid, seq, origin, ts uint64 }{
		{readerUID, 21, 21, 40},
		{audienceSize, 22, 20, 50},
	} {
		data, err := store.Counts.Positions(ctx, check.uid, []uint64{convID}, false)
		got := data.GetPointers()
		if check.uid == readerUID && (len(data.GetReads()) != 1 || data.Reads[0].ReadSeq != 12 || data.Reads[0].StateVer != 3 || !data.Reads[0].HasDeletes) {
			t.Fatalf("personal preview changed read state: %v", data)
		}
		if err != nil || len(got) != 1 || got[0].AudienceUid != check.uid || got[0].MsgSeq != check.seq || got[0].VisibleFromSeq != check.origin || got[0].SrvTs != check.ts {
			t.Fatalf("audience %d preview=%v err=%v", check.uid, got, err)
		}
	}
}
