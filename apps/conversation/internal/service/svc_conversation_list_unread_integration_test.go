package service

import (
	"fmt"
	"sync"
	"testing"

	"github.com/bytedance/sonic"

	storetest "lark/apps/msg_store/testutil"
	"lark/pkg/common/xsnowflake"
	conv "lark/pkg/proto/pb_conversation"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

// 用消息明细核对冷、热列表和总数；公共撤回后的少算不超过撤回次数。
func TestMemberCountsAgainstMessages(t *testing.T) {
	s, chat, db := listIntegrationService(t)
	if err := xsnowflake.NewSnowflake(75); err != nil {
		t.Fatal(err)
	}
	if err := chat.Exec("INSERT INTO conversation(conv_id,creator_uid,conv_type) VALUES(1,42,2); INSERT INTO conversation_member(conv_id,member_uid) VALUES(1,42),(1,7),(1,8);INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES(42,1,2),(7,1,2),(8,1,2)").Error; err != nil {
		t.Fatal(err)
	}
	w := storetest.NewStore(db)
	ctx := t.Context()
	step := 0
	id := func() string { step++; return fmt.Sprintf("00000000-0000-4000-8000-%012d", step) }
	send := func(u int64, visible ...uint64) *mq.MsgCommand {
		return &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Send{Send: &pb.SendReq{ConvId: 1, Uid: u, MsgType: 1, CliMsgId: id(), VisibleUids: visible, Body: "{}"}}}
	}
	read := func(u int64, n uint64) *mq.MsgCommand {
		return &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_MarkRead{MarkRead: &pb.MarkReadReq{ConvId: 1, Uid: u, ReadSeq: n, RequestUuid: id()}}}
	}
	recall := func(n uint64) *mq.MsgCommand {
		return &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Recall{Recall: &pb.RecallReq{ConvId: 1, Uid: 7, MsgSeq: n, RequestUuid: id()}}}
	}
	del := func(n uint64) *mq.MsgCommand {
		return &mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Delete{Delete: &pb.DeleteReq{ConvId: 1, Uid: 42, MsgSeq: n, RequestUuid: id()}}}
	}
	apply := func(m *mq.MsgCommand) {
		t.Helper()
		if err := w.Apply(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	checks := 0
	publicRecalls := uint64(0)
	check := func() {
		t.Helper()
		for _, uid := range []int64{42, 7, 8} {
			var want uint64
			err := db.Raw(`SELECT COUNT(*) FROM message m
 LEFT JOIN message_read_state r ON m.conv_id=r.conv_id AND r.uid=?
 LEFT JOIN message_user_delete d ON d.conv_id=m.conv_id AND d.msg_seq=m.msg_seq AND d.uid=?
 LEFT JOIN message_user_rule a ON a.conv_id=m.conv_id AND a.msg_seq=m.msg_seq AND a.uid=?
 WHERE m.conv_id=1 AND m.msg_seq>COALESCE(r.read_seq,0) AND m.sender_uid<>?
 AND m.status=0 AND m.deleted_ts=0 AND d.uid IS NULL AND (m.visibility_scope=0 OR a.uid IS NOT NULL)
 AND (m.unread_mode=1 OR (m.unread_mode=2 AND a.is_unread_target=1))`, uid, uid, uid, uid).Scan(&want).Error
			if err != nil {
				t.Fatal(err)
			}
			// 独立按原位置选预览，不使用摘要指针；撤回提示和原消息都受个人删除约束。
			var last uint64
			err = db.Raw(`SELECT m.msg_seq FROM message m
 WHERE m.conv_id=1 AND m.status=0 AND m.deleted_ts=0
 AND (m.visibility_scope=0 OR EXISTS (
   SELECT 1 FROM message_user_rule a WHERE a.conv_id=m.conv_id AND a.msg_seq=m.msg_seq AND a.uid=?))
 AND NOT EXISTS (SELECT 1 FROM message_user_delete d
   WHERE d.conv_id=m.conv_id AND d.uid=? AND d.msg_seq IN (m.msg_seq,m.ref_seq))
 ORDER BY IF(m.msg_type=?,m.ref_seq,m.msg_seq) DESC LIMIT 1`, uid, uid, pb.MsgType_MSG_TYPE_OPERATION_TIP).Scan(&last).Error
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				rows, err := s.listItems(ctx, uid, []uint64{1})
				if err != nil || len(rows) != 1 || rows[0] == nil {
					t.Fatalf("step=%d user=%d want=%d rows=%v err=%v", step, uid, want, rows, err)
				}
				if got := rows[0].UnreadCount; got > want || want-got > publicRecalls {
					t.Fatalf("step=%d user=%d unread=%d actual=%d public_recalls=%d", step, uid, got, want, publicRecalls)
				}
				if got := rows[0].GetLast().GetMsgSeq(); got != last {
					t.Fatalf("step=%d uid=%d preview=%d want=%d", step, uid, got, last)
				}
				total, err := s.UnreadCount(ctx, &conv.UnreadCountReq{Uid: uid})
				if err != nil || total.GetData().GetUnreadCount() != rows[0].UnreadCount {
					t.Fatalf("step=%d uid=%d item=%d total=%v err=%v", step, uid, rows[0].UnreadCount, total, err)
				}
				checks += 3
			}
		}
	}
	// 发号从 3 开始，撤回会插入一条不计数的通知。
	m := send(7)
	apply(m)
	apply(m)
	check()
	apply(send(42))
	check()
	apply(read(42, 6))
	check()
	apply(recall(3))
	publicRecalls++
	check()
	for i := 0; i < 26; i++ {
		apply(send([]int64{7, 42, 8}[i%3]))
	}
	check()
	apply(del(12))
	check()
	apply(del(12))
	check() // 不同请求重复删除同一消息
	apply(recall(12))
	publicRecalls++
	check()
	apply(send(7, 8))
	check()
	apply(send(7, 42))
	check()
	apply(read(42, 60))
	check()
	apply(read(42, 33))
	check()
	apply(read(42, 96))
	check() // 读到当前末尾
	apply(recall(96))
	check() // 定向消息已读后撤回
	apply(send(7, 42, 8))
	check()
	apply(del(102))
	check()
	apply(recall(102))
	check() // 同一条定向消息对已删除者和其他目标的影响不同
	apply(&mq.MsgCommand{ConvType: 2, Operation: &mq.MsgCommand_Forward{Forward: &pb.ForwardReq{ConvId: 1, Uid: 42, CliMsgId: id()}}})
	check()
	var wg sync.WaitGroup
	for i := 0; i < 24; i++ {
		cmd := send([]int64{7, 42, 8}[i%3])
		if i%4 == 0 {
			cmd = read(42, 108)
		}
		for range 2 {
			wg.Go(func() {
				if err := w.Apply(ctx, cmd); err != nil {
					t.Error(err)
				}
			})
		}
	}
	wg.Wait()
	check()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM message").Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 54 {
		t.Fatalf("unexpected rows %d", n)
	}
	t.Logf("verified %d comparisons, %d commands, %d messages", checks, step, n)
}

// 先读取列表预热缓存，再核对个人清空、撤回原位置和定向 @ 的边界。
func TestClearMentionUnread(t *testing.T) {
	s, chat, db := listIntegrationService(t)
	s.nowMillis = func() int64 { return 1234 }
	if err := xsnowflake.NewSnowflake(75); err != nil {
		t.Fatal(err)
	}
	if err := chat.Exec(`INSERT INTO conversation(conv_id,creator_uid,conv_type,member_ver) VALUES(1,7,2,1);
INSERT INTO conversation_member(conv_id,member_uid) VALUES(1,42),(1,7),(1,8);
INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES(42,1,2),(7,1,2),(8,1,2)`).Error; err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	w := storetest.NewStore(db)
	mention := func(target uint64, visible ...uint64) {
		t.Helper()
		req := &pb.SendReq{
			ConvId: 1, ConvType: 2, Uid: 7, MsgType: pb.MsgType_MSG_TYPE_MENTION_TEXT,
			CliMsgId:    fmt.Sprintf("00000000-0000-4000-8000-%012d", target),
			Body:        fmt.Sprintf(`{"content":"@a","mentions":[{"uid":"%d","offset":0,"length":2}]}`, target),
			VisibleUids: visible,
		}
		if err := w.Apply(ctx, &mq.MsgCommand{ConvType: 2, MemberVer: 1, Operation: &mq.MsgCommand_Send{Send: req}}); err != nil {
			t.Fatal(err)
		}
		// 名单从持久化正文读取；@所有人和指定成员均无需独立索引表。
		var body string
		if err := db.Raw("SELECT body FROM message WHERE conv_id=1 AND cli_msg_id=?", req.CliMsgId).Scan(&body).Error; err != nil {
			t.Fatal(err)
		}
		var at pb.AtMsg
		if err := sonic.UnmarshalString(body, &at); err != nil || len(at.Mentions) != 1 || at.Mentions[0].Uid != target {
			t.Fatalf("mention body=%q err=%v", body, err)
		}
	}
	check := func(uid int64, unread, last uint64) {
		t.Helper()
		rows, err := s.listItems(ctx, uid, []uint64{1})
		if err != nil || len(rows) != 1 || rows[0].UnreadCount != unread || rows[0].GetLast().GetMsgSeq() != last {
			t.Fatalf("uid=%d want unread=%d last=%d rows=%v err=%v", uid, unread, last, rows, err)
		}
		total, err := s.UnreadCount(ctx, &conv.UnreadCountReq{Uid: uid})
		if err != nil || total.GetCode() != 0 || total.GetData() == nil || total.GetData().GetUnreadCount() != unread {
			t.Fatalf("uid=%d want unread=%d total=%v err=%v", uid, unread, total, err)
		}
	}
	mention(0)
	check(42, 1, 3)
	for range 2 {
		resp, err := s.Clear(ctx, &conv.ClearReq{Uid: 42, ConvId: 1, ConvType: 2})
		if err != nil || resp.GetData() == nil || resp.Code != 0 {
			t.Fatalf("clear: %v %v", resp, err)
		}
		check(42, 0, 0)
		check(8, 1, 3)
	}
	recall := &pb.RecallReq{ConvId: 1, Uid: 7, MsgSeq: 3, RequestUuid: "00000000-0000-4000-8000-000000000001"}
	if err := w.Apply(ctx, &mq.MsgCommand{ConvType: 2, MemberVer: 1, Operation: &mq.MsgCommand_Recall{Recall: recall}}); err != nil {
		t.Fatal(err)
	}
	check(42, 0, 0)
	check(8, 0, 6)
	mention(42, 42)
	check(42, 1, 9)
	check(8, 0, 6)
	check(7, 0, 9)
}
