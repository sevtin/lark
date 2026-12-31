package service

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/IBM/sarama"
	"github.com/bytedance/sonic"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	groupclient "lark/apps/group/client"
	"lark/apps/internal/convaccess"
	"lark/pkg/constant"
	"lark/pkg/msgforward"
	dto "lark/pkg/proto/dto_msg"
	"lark/pkg/proto/dto_user"
	group "lark/pkg/proto/pb_group"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

type forwardBatchAccess struct {
	groupclient.GroupClient
	calls       int
	failCall    int
	permissions uint64
}

func (c *forwardBatchAccess) BatchAccess(_ context.Context, req *group.BatchAccessReq, _ ...grpc.CallOption) (*group.BatchAccessResp, error) {
	c.calls++
	if len(req.ConvIds) > msgforward.BatchSize {
		panic("unbounded permission RPC")
	}
	if c.calls == c.failCall {
		return nil, errors.New("permission RPC unavailable")
	}
	resp := &group.BatchAccessResp{}
	for _, id := range req.ConvIds {
		if id%7 == 0 {
			continue
		}
		a := &dto.Access{ConvId: id, ConvType: req.ConvType, MemberUid: uint64(req.Uid), MemberVer: 9, Permissions: c.permissions}
		if id%11 == 0 {
			a.ConvStatus = 1
		}
		resp.Data = append(resp.Data, a)
	}
	return resp, nil
}

type forwardBatchPublisher struct {
	batches   []*mq.MQBatchForwardBatch
	keys      []string
	failBatch int
}

func (p *forwardBatchPublisher) EnQueueTopic(topic string, message proto.Message, key string) (int32, int64, error) {
	if topic != constant.KafkaTopicMsgBatchForward {
		return 0, 0, errors.New("unexpected topic")
	}
	batch := proto.Clone(message).(*mq.MQBatchForwardBatch)
	p.batches = append(p.batches, batch)
	p.keys = append(p.keys, key)
	if int(batch.BatchIndex) == p.failBatch {
		return 0, 0, errors.New("broker confirmation failed")
	}
	return 0, 0, nil
}
func forwardTaskMessage(t *testing.T, count int) (*sarama.ConsumerMessage, *mq.MQBatchForwardTask) {
	t.Helper()
	ids := make([]string, count)
	for i := range ids {
		ids[i] = strconv.Itoa(i + 1)
	}
	data, err := sonic.Marshal([]msgforward.TargetGroup{{ConvType: 2, ConvIDs: ids}})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	_, _ = writer.Write(data)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	task := &mq.MQBatchForwardTask{Forward: &mq.BatchForwardContent{Uid: 42, ExpectedServerEpoch: "", Mode: pb.ForwardMode_FORWARD_MODE_MERGED, Messages: []*pb.Message{{ConvId: 7, ConvType: 2, MsgSeq: 1, SrvMsgId: 1, MsgType: pb.MsgType_MSG_TYPE_TEXT, Body: []byte(`{"content":"source"}`)}}}, RequestUuid: "550e8400-e29b-41d4-a716-446655440000", EventId: 123, TargetsGzip: buf.Bytes()}
	value, err := proto.Marshal(task)
	if err != nil {
		t.Fatal(err)
	}
	return &sarama.ConsumerMessage{Key: []byte("42:" + task.RequestUuid), Value: value}, task
}
func TestForwardTaskFiltersPermissionsAndContinuesFailedBatches(t *testing.T) {
	access := &forwardBatchAccess{failCall: 2}
	publisher := &forwardBatchPublisher{failBatch: 0}
	service := &msgService{users: senderClient{}, state: commandEpoch{}, routing: convaccess.New(nil, access), batchPublisher: publisher}
	message, _ := forwardTaskMessage(t, 1501)
	if err := service.consumeForwardTask(t.Context(), constant.KafkaTopicMsgForwardTask, message); err != nil {
		t.Fatal(err)
	}
	if access.calls != 4 || len(publisher.batches) != 4 {
		t.Fatalf("calls=%d batches=%d", access.calls, len(publisher.batches))
	}
	if len(publisher.batches[1].Targets) != 0 {
		t.Fatal("failed authorization batch must be empty")
	}
	for i, batch := range publisher.batches {
		if batch.LastBatch != (i == 3) || batch.TargetCount != 1501 || publisher.keys[i] != publisher.keys[0] {
			t.Fatal("last marker or partition key changed")
		}
		for _, target := range batch.Targets {
			if target.ConvId%7 == 0 || target.ConvId%11 == 0 || target.MemberVer != 9 {
				t.Fatalf("unauthorized snapshot: %v", target)
			}
		}
	}
	if len(publisher.batches[3].Targets) != 1 {
		t.Fatal("later batch was blocked")
	}
}
func TestForwardTaskHundredThousandUsesTwoHundredBatches(t *testing.T) {
	access := &forwardBatchAccess{}
	publisher := &forwardBatchPublisher{failBatch: -1}
	service := &msgService{users: senderClient{}, state: commandEpoch{}, routing: convaccess.New(nil, access), batchPublisher: publisher}
	message, _ := forwardTaskMessage(t, msgforward.MaxTargets)
	if err := service.consumeForwardTask(t.Context(), constant.KafkaTopicMsgForwardTask, message); err != nil {
		t.Fatal(err)
	}
	if access.calls != 200 || len(publisher.batches) != 200 || !publisher.batches[199].LastBatch {
		t.Fatalf("calls=%d batches=%d", access.calls, len(publisher.batches))
	}
}
func TestForwardTaskPublicationFailureDoesNotBlockAndCancellationRetries(t *testing.T) {
	access := &forwardBatchAccess{}
	publisher := &forwardBatchPublisher{failBatch: 0}
	service := &msgService{users: senderClient{}, state: commandEpoch{}, routing: convaccess.New(nil, access), batchPublisher: publisher}
	message, _ := forwardTaskMessage(t, 1)
	if err := service.consumeForwardTask(t.Context(), constant.KafkaTopicMsgForwardTask, message); err != nil {
		t.Fatalf("failed last publication should not retry the task: %v", err)
	}
	publisher.batches = nil
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := service.consumeForwardTask(ctx, constant.KafkaTopicMsgForwardTask, message); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if len(publisher.batches) != 0 {
		t.Fatal("cancelled task published a last marker")
	}
}

func TestBatchAccessEmptyPermissionListIsValid(t *testing.T) {
	routing := convaccess.New(nil, &forwardBatchAccess{})
	// 测试替身将会话7视为无访问权，返回成功的空列表。
	access, err := routing.BatchSendAccess(t.Context(), 42, []msgforward.Target{{ConvID: 7, ConvType: 2}})
	if err != nil || len(access) != 0 {
		t.Fatalf("empty access list must not become an RPC failure: %v %v", access, err)
	}
}

func TestIndividualForwardTaskKeepsSourceOrderAndOnlyFinalBatchCompletes(t *testing.T) {
	access := &forwardBatchAccess{}
	publisher := &forwardBatchPublisher{failBatch: 0}
	service := &msgService{users: senderClient{}, state: commandEpoch{}, routing: convaccess.New(nil, access), batchPublisher: publisher}
	message, task := forwardTaskMessage(t, 501)
	task.Forward.Mode = pb.ForwardMode_FORWARD_MODE_INDIVIDUAL
	task.Forward.Messages = []*pb.Message{
		{ConvId: 9, ConvType: 2, MsgSeq: 1, SrvMsgId: 1, MsgType: pb.MsgType_MSG_TYPE_TEXT, Body: []byte(`{"content":"first"}`)},
		{ConvId: 9, ConvType: 2, MsgSeq: 2, SrvMsgId: 2, MsgType: pb.MsgType_MSG_TYPE_FILE, Body: []byte(`{"source":{"resource_id":"file"},"file_name":"second"}`)},
	}
	message.Value, _ = proto.Marshal(task)
	if err := service.consumeForwardTask(t.Context(), constant.KafkaTopicMsgForwardTask, message); err != nil {
		t.Fatal(err)
	}
	if len(publisher.batches) != 4 {
		t.Fatalf("batches=%d", len(publisher.batches))
	}
	for index, batch := range publisher.batches {
		if batch.SourceIndex != uint32(index/2) || len(batch.Forward.Messages) != 1 || batch.LastBatch != (index == 3) {
			t.Fatalf("source order or final marker: %v", batch)
		}
	}
	if string(publisher.batches[0].Forward.Messages[0].Body) != `{"content":"first"}` || publisher.batches[2].Forward.Messages[0].MsgType != pb.MsgType_MSG_TYPE_FILE {
		t.Fatal("source snapshot or type was changed")
	}
}

func TestForwardPermissionUsesActualMessageType(t *testing.T) {
	service := &msgService{routing: convaccess.New(nil, &forwardBatchAccess{permissions: constant.ConversationRestrictMedia})}
	// 禁止媒体的会话仍允许逐条转发文字，但过滤图片和合并卡片。
	for _, typ := range []pb.MsgType{pb.MsgType_MSG_TYPE_TEXT, pb.MsgType_MSG_TYPE_IMAGE, pb.MsgType_MSG_TYPE_MERGE_FORWARD} {
		result, err := service.prepareForwardBatch(t.Context(), 42, []msgforward.Target{{ConvID: 1, ConvType: 2}}, &dto_user.UserDisplay{Nickname: "sender"}, typ)
		want := 0
		if typ == pb.MsgType_MSG_TYPE_TEXT {
			want = 1
		}
		if err != nil || len(result) != want {
			t.Fatalf("type %v: %v %v", typ, result, err)
		}
	}
}
