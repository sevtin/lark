package service

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strconv"

	"github.com/bytedance/sonic"
	"seqb"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/msgforward"
	"lark/pkg/msgpolicy"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

type batchSequenceAllocator interface {
	NextBatchAfter(ctx context.Context, floors map[string]int64) (*seqb.BatchResult, error)
}

type forwardWriteItem struct {
	target  *mq.BatchForwardTarget
	request *pb.ForwardReq
	hash    string
}

// writeForwardBatch 每批一个显式事务，发号使用独立连接池，允许事务回滚后留下号洞。
func (s *Store) writeForwardBatch(ctx context.Context, batch *mq.MQBatchForwardBatch) error {
	if len(batch.Targets) == 0 {
		return nil
	}
	items := make([]forwardWriteItem, 0, len(batch.Targets))
	for _, target := range batch.Targets {
		req := protoForwardTarget(batch, target)
		var hashRequest msgpolicy.Request = req
		if batch.Forward.Mode == pb.ForwardMode_FORWARD_MODE_INDIVIDUAL {
			source := batch.Forward.Messages[0]
			hashRequest = &pb.SendReq{
				Uid:                 req.Uid,
				ConvId:              req.ConvId,
				ConvType:            req.ConvType,
				CliMsgId:            req.CliMsgId,
				MsgType:             source.MsgType,
				Body:                string(source.Body),
				ExpectedServerEpoch: req.ExpectedServerEpoch,
			}
		}
		hash, err := msgpolicy.RequestHash(hashRequest)
		if err != nil {
			return err
		}
		items = append(items, forwardWriteItem{target: target, request: req, hash: hash})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].target.ConvId < items[j].target.ConvId })
	ids := make([]uint64, 0, len(items))
	uuids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.target.ConvId)
		uuids = append(uuids, item.request.CliMsgId)
	}
	tx, err := xmysql.BeginTx(ctx, s.DB)
	if err != nil {
		return fmt.Errorf("begin batch forward transaction: %w", err)
	}
	defer xmysql.Rollback(tx)
	heads, err := s.Heads.LockManyTx(ctx, tx, ids)
	if err != nil {
		return err
	}
	// 锁齐目标后初始化一致性读视图，保持与单条消息写入相同的代次和回执顺序。
	epoch, err := s.State.EpochTx(ctx, tx)
	if err != nil {
		return err
	}
	if epoch != batch.Forward.ExpectedServerEpoch {
		return fmt.Errorf("batch forward execution epoch changed")
	}
	receipts, err := s.Receipts.FindForwardTx(ctx, tx, uint64(batch.Forward.Uid), uuids)
	if err != nil {
		return err
	}
	headByID := make(map[uint64]*po.MessageCommitHead, len(heads))
	for _, head := range heads {
		headByID[head.ConvId] = head
	}
	pending := make([]forwardWriteItem, 0, len(items))
	for _, item := range items {
		if receipt := receipts[item.request.CliMsgId]; receipt != nil {
			if err := checkCommandReceipt(receipt, item.target.ConvId, item.hash); err != nil {
				slog.ErrorContext(ctx, "batch forward receipt conflict; skipping conversation", "conv_id", item.target.ConvId, "error", err)
			}
			continue
		}
		if headByID[item.target.ConvId] == nil {
			return fmt.Errorf("batch forward head missing")
		}
		pending = append(pending, item)
	}
	if len(pending) == 0 {
		return xmysql.Commit(tx)
	}
	positions, events, err := s.allocateForwardSequences(ctx, pending, headByID)
	if err != nil {
		return err
	}
	body, err := sonic.MarshalString(&pb.MergeMsg{Title: batch.Forward.Title, Items: batch.Forward.Messages})
	if err != nil {
		return err
	}
	msgType := pb.MsgType_MSG_TYPE_MERGE_FORWARD
	if batch.Forward.Mode == pb.ForwardMode_FORWARD_MODE_INDIVIDUAL {
		msgType, body = batch.Forward.Messages[0].MsgType, string(batch.Forward.Messages[0].Body)
	}
	now := uint64(s.nowMillis())
	messages := make([]*po.Message, 0, len(pending))
	newHeads := make([]*po.MessageCommitHead, 0, len(pending))
	bases := make([]po.MessageReadState, 0, len(pending))
	newReceipts := make([]*po.MessageRequestReceipt, 0, len(pending))
	outbox := make([]*po.MessageOutbox, 0, len(pending))
	changes := make([]*po.MessageChange, 0, len(pending))
	changedIDs := make([]uint64, 0, len(pending))
	for _, item := range pending {
		if positions[item.target.ConvId] == 0 || events[item.target.ConvId] == 0 {
			continue
		}
		target, req := item.target, item.request
		seq, eventSeq := uint64(positions[target.ConvId]), uint64(events[target.ConvId])
		command := &mq.MsgCommand{ConvType: target.ConvType, ReceiverUid: target.ReceiverUid, SenderName: target.SenderName, SenderAvatar: target.SenderAvatar}
		message := forwardMessage(req, command, seq, eventSeq, s.newID(), now, body)
		message.MsgType = uint32(msgType)
		if batch.Forward.Mode == pb.ForwardMode_FORWARD_MODE_INDIVIDUAL {
			message.ForwardParentId = batch.Forward.Messages[0].SrvMsgId
		}
		messages = append(messages, message)
		head := headByID[target.ConvId]
		head.MsgSeq = seq
		head.EventSeq = eventSeq
		head.TotalMsgCount++
		head.PreviewMsgSeq = seq
		head.PreviewVisibleFromSeq = seq
		head.PreviewSrvTs = now
		newHeads = append(newHeads, head)
		bases = append(bases, po.MessageReadState{ConvId: target.ConvId, Uid: uint64(req.Uid), MsgCount: 1})
		newReceipts = append(newReceipts, &po.MessageRequestReceipt{SenderUid: uint64(req.Uid), Operation: "forward", RequestUuid: req.CliMsgId, ConvId: req.ConvId, RequestHash: item.hash, MsgSeq: seq, SrvMsgId: message.SrvMsgId})
		notice := &mq.MsgNotification{EventId: s.newID(), ConvId: target.ConvId, EventSeq: eventSeq, MsgSeq: seq, SrvMsgId: message.SrvMsgId, ActorUid: req.Uid, Operation: pb.MsgOperation_MSG_OPERATION_FORWARD, RequestUuid: req.CliMsgId, MemberVer: target.MemberVer, ExcludedUids: []int64{req.Uid}}
		payload, err := sonic.MarshalString(notice)
		if err != nil {
			return err
		}
		outbox = append(outbox, &po.MessageOutbox{EventId: notice.EventId, StreamType: 1, StreamId: target.ConvId, EventSeq: eventSeq, Payload: &payload, CreatedTs: now})
		changes = append(changes, &po.MessageChange{ConvId: target.ConvId, EventSeq: eventSeq, MsgSeq: seq, Created: true})
		changedIDs = append(changedIDs, target.ConvId)
	}
	if err := s.Messages.CreateManyTx(ctx, tx, messages); err != nil {
		return err
	}
	if err := s.Reads.IncrementSenderCountsTx(ctx, tx, bases); err != nil {
		return err
	}
	if err := s.Heads.AdvanceManyTx(ctx, tx, newHeads); err != nil {
		return err
	}
	if err := s.Receipts.CreateManyTx(ctx, tx, newReceipts); err != nil {
		return err
	}
	if err := s.Changes.CreateManyTx(ctx, tx, changes); err != nil {
		return err
	}
	if err := s.Outbox.CreateManyTx(ctx, tx, outbox); err != nil {
		return err
	}
	if err := s.SyncPending.EnqueueConversationsTx(ctx, tx, changedIDs); err != nil {
		return err
	}
	if err := xmysql.Commit(tx); err != nil {
		return fmt.Errorf("commit batch forward: %w", err)
	}
	return nil
}

func protoForwardTarget(batch *mq.MQBatchForwardBatch, target *mq.BatchForwardTarget) *pb.ForwardReq {
	items := make([]*pb.ForwardItem, 0, len(batch.Forward.Messages))
	for _, source := range batch.Forward.Messages {
		items = append(items, &pb.ForwardItem{ConvId: source.ConvId, SrvMsgId: source.SrvMsgId})
	}
	id := msgforward.ChildUUID(batch.RequestUuid, target.ConvId)
	if batch.Forward.Mode == pb.ForwardMode_FORWARD_MODE_INDIVIDUAL {
		id = msgforward.ChildUUID(id, uint64(batch.SourceIndex)+1)
	}
	return &pb.ForwardReq{
		Uid:                 batch.Forward.Uid,
		SessionId:           batch.Forward.SessionId,
		ConvId:              target.ConvId,
		ConvType:            target.ConvType,
		CliMsgId:            id,
		Items:               items,
		Title:               batch.Forward.Title,
		ExpectedServerEpoch: batch.Forward.ExpectedServerEpoch,
	}
}
func (s *Store) allocateForwardSequences(ctx context.Context, items []forwardWriteItem, heads map[uint64]*po.MessageCommitHead) (map[uint64]int64, map[uint64]int64, error) {
	messageAllocator, ok := s.Sequences.Messages.(batchSequenceAllocator)
	if !ok {
		return nil, nil, fmt.Errorf("message allocator does not support batch allocation")
	}
	eventAllocator, ok := s.Sequences.Events.(batchSequenceAllocator)
	if !ok {
		return nil, nil, fmt.Errorf("event allocator does not support batch allocation")
	}
	messageFloors := make(map[string]int64, len(items))
	eventFloors := make(map[string]int64, len(items))
	for _, item := range items {
		head := heads[item.target.ConvId]
		if head.MsgSeq >= uint64(seqb.MaxSeq) || head.EventSeq >= uint64(seqb.MaxSeq) {
			slog.ErrorContext(ctx, "batch forward sequence floor exhausted; skipping conversation", "conv_id", head.ConvId)
			continue
		}
		id := strconv.FormatUint(head.ConvId, 10)
		messageFloors[id] = int64(head.MsgSeq)
		eventFloors[id] = int64(head.EventSeq)
	}
	// 单会话事件发号失败后，不再为它申请消息号码。
	eventResult, err := eventAllocator.NextBatchAfter(ctx, eventFloors)
	if err != nil {
		return nil, nil, fmt.Errorf("allocate batch event sequences: %w", err)
	}
	for id, floor := range eventFloors {
		if eventResult.Failures[id] != nil || eventResult.Values[id] <= floor {
			slog.ErrorContext(ctx, "batch forward event sequence failed; skipping conversation", "conv_id", id, "error", eventResult.Failures[id])
			delete(messageFloors, id)
		}
	}
	messageResult, err := messageAllocator.NextBatchAfter(ctx, messageFloors)
	if err != nil {
		return nil, nil, fmt.Errorf("allocate batch message sequences: %w", err)
	}
	positions := make(map[uint64]int64, len(items))
	events := make(map[uint64]int64, len(items))
	for _, item := range items {
		convID := item.target.ConvId
		id := strconv.FormatUint(convID, 10)
		floor, pending := messageFloors[id]
		if !pending {
			continue
		}
		if messageResult.Failures[id] != nil || messageResult.Values[id] <= floor {
			slog.ErrorContext(ctx, "batch forward message sequence failed; skipping conversation", "conv_id", convID, "error", messageResult.Failures[id])
			continue
		}
		positions[convID] = messageResult.Values[id]
		events[convID] = eventResult.Values[id]
	}
	return positions, events, nil
}
