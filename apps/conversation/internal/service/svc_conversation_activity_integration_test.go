package service

import (
	"testing"

	"github.com/IBM/sarama"
	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"

	"lark/domain/po"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/constant"
	mq "lark/pkg/proto/pb_mq"
	msg "lark/pkg/proto/pb_msg"
)

func TestActivityProjectionOrdersPublicAndTargetedMessages(t *testing.T) {
	s, chat, message := listIntegrationService(t)
	ctx := t.Context()
	if err := chat.Exec(`INSERT INTO conversation(conv_id,creator_uid,conv_type) VALUES(1,42,2),(2,42,2);
INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES(42,1,2),(42,2,2)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := message.Exec(`INSERT INTO message_commit_head(conv_id,msg_seq,event_seq,preview_msg_seq,preview_visible_from_seq,preview_srv_ts)
VALUES(1,10,10,9,9,900),(2,5,5,5,5,950);
INSERT INTO message_read_state(conv_id,uid,preview_msg_seq,preview_visible_from_seq,preview_srv_ts)
VALUES(1,42,10,10,1000)`).Error; err != nil {
		t.Fatal(err)
	}
	activity := NewConversationActivity(
		repo.NewServiceStateRepository(chat), s.query.History,
		repo.NewConversationPublicActivityRepository(chat),
		repo.NewConversationPersonalActivityRepository(chat),
		query.NewConversationActivityQuery(chat),
	)
	s.query.Activity = activity
	order, err := s.listOrder(ctx, 42)
	if err != nil || len(order) != 2 || order[0] != 2 || order[1] != 1 {
		t.Fatalf("initial projected order=%v err=%v", order, err)
	}
	rows, err := activity.query.ForUser(ctx, 42, []uint64{1, 2})
	if err != nil || len(rows) != 2 || rows[0].PublicID == nil || rows[0].PersonalID == nil {
		t.Fatalf("missing lazy activity projection: rows=%v err=%v", rows, err)
	}
	// 足够多的无关共享行使小表全扫不再是优化器的低成本选择。
	other := make([]po.ConversationPublicActivity, 2000)
	for i := range other {
		other[i] = po.ConversationPublicActivity{ConvId: uint64(10000 + i), SourceEpoch: "test"}
	}
	if err := activity.public.UpsertBatch(ctx, other); err != nil {
		t.Fatal(err)
	}
	var plan []struct {
		Table string `gorm:"column:table"`
		Type  string `gorm:"column:type"`
		Key   string `gorm:"column:key"`
	}
	if err := chat.Raw(`EXPLAIN SELECT a.conv_id,a.source_epoch,a.msg_seq,
a.preview_msg_seq,a.preview_visible_from_seq,a.preview_srv_ts,a.refreshed_ts,
p.source_epoch,p.has_deletes,p.preview_msg_seq,p.preview_visible_from_seq,p.preview_srv_ts,p.refreshed_ts
FROM conversation_public_activity a
LEFT JOIN conversation_personal_activity p ON p.uid=? AND p.conv_id=a.conv_id
WHERE a.conv_id IN ?`, 42, []uint64{1, 2}).Scan(&plan).Error; err != nil {
		t.Fatal(err)
	}
	if len(plan) != 2 || plan[0].Key != "PRIMARY" || plan[0].Type != "range" || plan[1].Key != "PRIMARY" || plan[1].Type != "eq_ref" {
		t.Fatalf("activity query missed primary indexes: %+v", plan)
	}
	if err := message.Exec(`UPDATE message_commit_head SET msg_seq=12,event_seq=12,
preview_msg_seq=12,preview_visible_from_seq=12,preview_srv_ts=1100 WHERE conv_id=2`).Error; err != nil {
		t.Fatal(err)
	}
	if err := activity.Refresh(ctx, 2, nil); err != nil {
		t.Fatal(err)
	}
	order, err = s.listOrder(ctx, 42)
	if err != nil || len(order) != 2 || order[0] != 1 || order[1] != 2 {
		t.Fatalf("refreshed projected order=%v err=%v", order, err)
	}
	if err := activity.public.UpsertBatch(ctx, []po.ConversationPublicActivity{{ConvId: 2, SourceEpoch: "test", EventSeq: 5, PreviewMsgSeq: 5, PreviewSrvTs: 950}}); err != nil {
		t.Fatal(err)
	}
	var projected po.ConversationPublicActivity
	if err := chat.Where("conv_id=?", 2).First(&projected).Error; err != nil || projected.EventSeq != 12 || projected.PreviewMsgSeq != 12 {
		t.Fatalf("stale event overwrote projection: row=%+v err=%v", projected, err)
	}
	if err := message.Exec(`INSERT INTO message_read_state(conv_id,uid,preview_msg_seq,preview_visible_from_seq,preview_srv_ts)
VALUES(1,7,10,10,1050)`).Error; err != nil {
		t.Fatal(err)
	}
	envelope := &mq.MQMessage{TargetUids: []int64{7}, Msg: &msg.Message{ConvId: 1, MsgSeq: 10, VisibilityScope: 1}}
	raw, err := proto.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	if err := activity.consume(ctx, constant.KafkaTopicMsgStore, &sarama.ConsumerMessage{Key: []byte("1"), Value: raw}); err != nil {
		t.Fatal(err)
	}
	var targeted po.ConversationPersonalActivity
	if err := chat.Where("uid=? AND conv_id=?", 7, 1).First(&targeted).Error; err != nil || targeted.PreviewMsgSeq != 10 || targeted.PreviewSrvTs != 1050 {
		t.Fatalf("targeted event missed its explicit audience: row=%+v err=%v", targeted, err)
	}
	if err := activity.personal.UpsertBatch(ctx, []po.ConversationPersonalActivity{{Uid: 7, ConvId: 1, SourceEpoch: "test", SourceEventSeq: 1, PreviewMsgSeq: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := chat.Where("uid=? AND conv_id=?", 7, 1).First(&targeted).Error; err != nil || targeted.PreviewMsgSeq != 10 {
		t.Fatalf("stale targeted event overwrote projection: row=%+v err=%v", targeted, err)
	}
	if err := message.Exec(`UPDATE message_read_state SET has_deletes=1,state_ver=1 WHERE conv_id=1 AND uid=7`).Error; err != nil {
		t.Fatal(err)
	}
	body, err := sonic.Marshal(&msg.OperationTipMsg{Operation: msg.MsgOperation_MSG_OPERATION_DELETE})
	if err != nil {
		t.Fatal(err)
	}
	deleteEvent := &mq.MQMessage{TargetUids: []int64{7}, Msg: &msg.Message{ConvId: 1, MsgType: msg.MsgType_MSG_TYPE_OPERATION_TIP, Body: body}}
	raw, err = proto.Marshal(deleteEvent)
	if err != nil {
		t.Fatal(err)
	}
	if err := activity.consume(ctx, constant.KafkaTopicMsgStore, &sarama.ConsumerMessage{Key: []byte("1"), Value: raw}); err != nil {
		t.Fatal(err)
	}
	if err := chat.Where("uid=? AND conv_id=?", 7, 1).First(&targeted).Error; err != nil || !targeted.HasDeletes {
		t.Fatalf("personal deletion did not mark preview exception: row=%+v err=%v", targeted, err)
	}
	// 个人删除只推进 state_ver；删除前读取的同 event_seq 快照不得覆盖删除标记。
	if err := activity.personal.UpsertBatch(ctx, []po.ConversationPersonalActivity{{
		Uid: 7, ConvId: 1, SourceEpoch: targeted.SourceEpoch,
		SourceEventSeq: targeted.SourceEventSeq, SourceStateVer: 0,
		HasDeletes: false, PreviewMsgSeq: 10,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := chat.Where("uid=? AND conv_id=?", 7, 1).First(&targeted).Error; err != nil || !targeted.HasDeletes || targeted.SourceStateVer != 1 {
		t.Fatalf("stale personal state overwrote deletion: row=%+v err=%v", targeted, err)
	}
	publicEvent := &mq.MQMessage{Msg: &msg.Message{ConvId: 1, MsgSeq: 10}}
	raw, err = proto.Marshal(publicEvent)
	if err != nil {
		t.Fatal(err)
	}
	if err := activity.consume(ctx, constant.KafkaTopicMsgStore, &sarama.ConsumerMessage{Key: []byte("1"), Value: raw}); err != nil {
		t.Fatal(err)
	}
	var otherUsers int64
	if err := chat.Model(&po.ConversationPersonalActivity{}).Where("uid=? AND conv_id=?", 8, 1).Count(&otherUsers).Error; err != nil || otherUsers != 0 {
		t.Fatalf("public event expanded to an unrelated user: count=%d err=%v", otherUsers, err)
	}
	// 模拟消费组越过保留期而漏掉消息；过期投影在下一次排序读取时回源修复。
	if err := message.Exec(`UPDATE message_commit_head SET msg_seq=13,event_seq=13,
preview_msg_seq=13,preview_visible_from_seq=13,preview_srv_ts=1200 WHERE conv_id=2`).Error; err != nil {
		t.Fatal(err)
	}
	if err := chat.Exec(`UPDATE conversation_public_activity SET refreshed_ts=0 WHERE conv_id=2`).Error; err != nil {
		t.Fatal(err)
	}
	if err := chat.Exec(`UPDATE conversation_public_activity SET refreshed_ts=9999999999999 WHERE conv_id=1`).Error; err != nil {
		t.Fatal(err)
	}
	if err := chat.Exec(`UPDATE conversation_personal_activity SET refreshed_ts=9999999999999 WHERE uid=42 AND conv_id=1`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := activity.ReadSources(ctx, 42, []uint64{1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := chat.Where("conv_id=?", 2).First(&projected).Error; err != nil || projected.EventSeq != 13 || projected.PreviewMsgSeq != 13 || projected.RefreshedTs == 0 {
		t.Fatalf("expired activity was not repaired: row=%+v err=%v", projected, err)
	}
	var unchanged po.ConversationPublicActivity
	if err := chat.Where("conv_id=?", 1).First(&unchanged).Error; err != nil || unchanged.RefreshedTs != 9999999999999 {
		t.Fatalf("fresh activity was rewritten with stale batch: row=%+v err=%v", unchanged, err)
	}
	if err := activity.public.UpsertBatch(ctx, []po.ConversationPublicActivity{{ConvId: 2, SourceEpoch: "next", EventSeq: 1, PreviewMsgSeq: 1}}); err != nil {
		t.Fatal(err)
	}
	if err := chat.Where("conv_id=?", 2).First(&projected).Error; err != nil || projected.SourceEpoch != "next" || projected.EventSeq != 1 || projected.PreviewMsgSeq != 1 {
		t.Fatalf("new epoch was blocked by prior watermark: row=%+v err=%v", projected, err)
	}
}
