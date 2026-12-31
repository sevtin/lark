package service

import (
	"testing"

	storetest "lark/apps/msg_store/testutil"
	"lark/pkg/common/xsnowflake"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

func TestPublicRecallDoesNotRewriteReaders(t *testing.T) {
	_, _, db := listIntegrationService(t)
	if err := xsnowflake.NewSnowflake(75); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	store := storetest.NewStore(db)
	apply := func(cmd *mq.MsgCommand) {
		t.Helper()
		if err := store.Apply(ctx, cmd); err != nil {
			t.Fatal(err)
		}
	}
	const convID = 1
	const sender = 7
	apply(&mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Send{Send: &pb.SendReq{ConvId: convID, Uid: sender, MsgType: 1, CliMsgId: "00000000-0000-4000-8000-000000000001", Body: "{}"}}})
	// 模拟一万名已读成员。禁止修改任何个人行，使逐成员写入直接导致撤回事务失败。
	if err := db.Exec(`INSERT INTO message_read_state(conv_id,uid,read_seq,msg_count)
 WITH RECURSIVE digit(n) AS (SELECT 0 UNION ALL SELECT n+1 FROM digit WHERE n<9)
 SELECT 1,100+a.n+10*b.n+100*c.n+1000*d.n,3,1 FROM digit a CROSS JOIN digit b CROSS JOIN digit c CROSS JOIN digit d;
 CREATE TRIGGER reject_reader_update BEFORE UPDATE ON message_read_state FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='unexpected reader update'`).Error; err != nil {
		t.Fatal(err)
	}
	recall := &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Recall{Recall: &pb.RecallReq{ConvId: convID, Uid: sender, MsgSeq: 3, RequestUuid: "00000000-0000-4000-8000-000000000002"}}}
	apply(recall)
	apply(recall)
	var readers int64
	if err := db.Table("message_read_state").Where("conv_id=1 AND msg_count=1").Count(&readers).Error; err != nil || readers != 10001 {
		t.Fatalf("stored baselines=%d err=%v", readers, err)
	}
	for _, uid := range []uint64{sender, 100, 10099} {
		data, err := store.Counts.Positions(ctx, uid, []uint64{convID}, false)
		heads, reads := data.GetHeads(), data.GetReads()
		if len(data.GetPointers()) != 1 || data.Pointers[0].VisibleFromSeq != 3 || data.Pointers[0].MsgSeq != 6 || data.Pointers[0].AudienceUid != 0 {
			t.Fatalf("public recall lost original position: %v err=%v", data, err)
		}
		if err != nil || len(heads) != 1 || heads[0].TotalMsgCount != 0 || len(reads) != 1 || reads[0].MsgCount != 1 {
			t.Fatalf("uid=%d heads=%v reads=%v err=%v", uid, heads, reads, err)
		}
	}
	if err := db.Exec("DROP TRIGGER reject_reader_update").Error; err != nil {
		t.Fatal(err)
	}
	apply(&mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_MarkRead{MarkRead: &pb.MarkReadReq{
		ConvId: convID, Uid: 100, ReadSeq: 6, RequestUuid: "00000000-0000-4000-8000-000000000003",
	}}})
	data, err := store.Counts.Positions(ctx, 100, []uint64{convID}, false)
	if err != nil || len(data.GetReads()) != 1 || data.Reads[0].MsgCount != 0 || data.Reads[0].ReadSeq != 6 {
		t.Fatalf("read advance did not recalculate baseline: %v %v", data, err)
	}
}
