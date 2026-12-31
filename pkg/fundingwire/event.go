package fundingwire

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"

	"lark/pkg/constant"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

// UUID uses a fixed UUIDv5 namespace; every retry of one event has the same identity.
func UUID(eventID uint64) string {
	namespace := []byte{0x89, 0xf8, 0x78, 0xa1, 0x06, 0x2b, 0x47, 0xcf, 0x9b, 0xa2, 0xc6, 0x0a, 0xc5, 0xcf, 0x13, 0x94}
	h := sha1.New()
	_, _ = h.Write(namespace)
	_, _ = h.Write([]byte(strconv.FormatUint(eventID, 10)))
	b := h.Sum(nil)[:16]
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	s := hex.EncodeToString(b)
	return s[:8] + "-" + s[8:12] + "-" + s[12:16] + "-" + s[16:20] + "-" + s[20:]
}

func New(eventID uint64, bizID uint64, epoch string, conversation *mq.FundingConversation, body proto.Message) (*mq.MQFundingEvent, error) {
	e := &mq.MQFundingEvent{EventId: eventID, BizId: bizID, RequestUuid: UUID(eventID), ServerEpoch: epoch, Conversation: conversation}
	switch v := body.(type) {
	case *pb.RedEnvelopeMsg:
		e.Business = &mq.MQFundingEvent_EnvelopePaid{EnvelopePaid: v}
	case *pb.RedEnvelopeClaimMsg:
		e.Business = &mq.MQFundingEvent_EnvelopeClaimed{EnvelopeClaimed: v}
	case *pb.RedEnvelopeRefundMsg:
		e.Business = &mq.MQFundingEvent_EnvelopeReturned{EnvelopeReturned: v}
	case *pb.TransferMsg:
		e.Business = &mq.MQFundingEvent_TransferPaid{TransferPaid: v}
	case *pb.TransferReceivedMsg:
		e.Business = &mq.MQFundingEvent_TransferReceived{TransferReceived: v}
	case *pb.TransferRefundMsg:
		e.Business = &mq.MQFundingEvent_TransferReturned{TransferReturned: v}
	default:
		return nil, errors.New("unsupported committed funding business")
	}
	return e, Validate(e)
}

// EventType对应wallet_outbox枚举，由互斥事实类型推导，不接受另一个可冲突的类型字段。
func EventType(e *mq.MQFundingEvent) uint32 {
	switch e.GetBusiness().(type) {
	case *mq.MQFundingEvent_EnvelopePaid:
		return constant.WalletEventEnvelopePay
	case *mq.MQFundingEvent_EnvelopeClaimed:
		return constant.WalletEventEnvelopeClaim
	case *mq.MQFundingEvent_EnvelopeReturned:
		return constant.WalletEventEnvelopeReturn
	case *mq.MQFundingEvent_TransferPaid:
		return constant.WalletEventTransferPay
	case *mq.MQFundingEvent_TransferReceived:
		return constant.WalletEventTransferReceive
	case *mq.MQFundingEvent_TransferReturned:
		return constant.WalletEventTransferReturn
	}
	return 0
}

func Validate(e *mq.MQFundingEvent) error {
	c := e.GetConversation()
	if e == nil || c == nil || e.EventId == 0 || e.EventId > math.MaxInt64 || e.BizId == 0 || e.BizId > math.MaxInt64 || e.ServerEpoch == "" || e.RequestUuid != UUID(e.EventId) {
		return errors.New("invalid funding event identity")
	}
	if c.ConvId == 0 || c.SenderUid == 0 || c.SenderUid > math.MaxInt64 || (c.ConvType != constant.ConversationTypePrivate && c.ConvType != constant.ConversationTypeGroup) || c.ReceiverUid > math.MaxInt64 || (c.ConvType == constant.ConversationTypePrivate && (c.ReceiverUid == 0 || c.ReceiverUid == c.SenderUid)) || c.MemberVer == 0 {
		return errors.New("unsupported or invalid funding conversation")
	}
	var event, biz, sender, receiver, amount uint64
	var currency string
	var asset pb.WalletAssetType
	switch EventType(e) {
	case constant.WalletEventEnvelopePay:
		v := e.GetEnvelopePaid()
		if v == nil {
			return errors.New("missing envelope payment")
		}
		event, biz, sender = v.EventId, v.EnvelopeId, v.SenderUid
		currency, asset = v.Currency, v.AssetType
		if !validEnvelopeScope(c, v) || v.PaidTs == 0 || v.ExpiresTs <= v.PaidTs || (v.EnvelopeType != pb.RedEnvelopeType_RED_ENVELOPE_TYPE_EQUAL && v.EnvelopeType != pb.RedEnvelopeType_RED_ENVELOPE_TYPE_RANDOM) {
			return errors.New("invalid envelope payment")
		}
	case constant.WalletEventEnvelopeClaim:
		v := e.GetEnvelopeClaimed()
		if v == nil {
			return errors.New("missing envelope claim")
		}
		event, biz, sender, receiver, amount = v.EventId, v.ClaimId, v.SenderUid, v.ReceiverUid, v.Amount
		currency, asset = v.Currency, v.AssetType
		if v.EnvelopeId == 0 || v.ClaimedTs == 0 || v.ReceiverUid == 0 {
			return errors.New("invalid envelope claim event")
		}
	case constant.WalletEventEnvelopeReturn:
		v := e.GetEnvelopeReturned()
		if v == nil {
			return errors.New("missing envelope return")
		}
		event, biz, sender, amount = v.EventId, v.EnvelopeId, v.SenderUid, v.RefundedAmount
		currency, asset = v.Currency, v.AssetType
		if v.RefundedCount == 0 || v.RefundedCount > constant.EnvelopeMaximumShares || (c.ConvType == constant.ConversationTypePrivate && v.RefundedCount != 1) || v.FinishedTs == 0 {
			return errors.New("invalid envelope refund event")
		}
	case constant.WalletEventTransferPay:
		v := e.GetTransferPaid()
		if v == nil {
			return errors.New("missing transfer payment")
		}
		event, biz, sender, receiver, amount = v.EventId, v.TransferId, v.SenderUid, v.ReceiverUid, v.Amount
		currency, asset = v.Currency, v.AssetType
		if v.CreatedTs == 0 || v.ExpiresTs <= v.CreatedTs {
			return errors.New("invalid transfer payment")
		}
	case constant.WalletEventTransferReceive:
		v := e.GetTransferReceived()
		if v == nil {
			return errors.New("missing transfer receipt")
		}
		event, biz, sender, receiver, amount = v.EventId, v.TransferId, v.SenderUid, v.ReceiverUid, v.Amount
		currency, asset = v.Currency, v.AssetType
		if v.ReceivedTs == 0 {
			return errors.New("invalid transfer receipt")
		}
	case constant.WalletEventTransferReturn:
		v := e.GetTransferReturned()
		if v == nil {
			return errors.New("missing transfer return")
		}
		event, biz, sender, receiver, amount = v.EventId, v.TransferId, v.SenderUid, v.ReceiverUid, v.Amount
		currency, asset = v.Currency, v.AssetType
		if v.RefundedTs == 0 || v.RefundRequestedTs == 0 || (v.RefundType != pb.TransferRefundType_TRANSFER_REFUND_TYPE_RECEIVER && v.RefundType != pb.TransferRefundType_TRANSFER_REFUND_TYPE_TIMEOUT) {
			return errors.New("invalid transfer refund")
		}
	default:
		return errors.New("unknown funding business")
	}
	if (EventType(e) == constant.WalletEventTransferPay || EventType(e) == constant.WalletEventTransferReceive || EventType(e) == constant.WalletEventTransferReturn) && (receiver == 0 || receiver == sender) {
		return errors.New("transfer requires a distinct receiver")
	}
	if event != e.EventId || biz != e.BizId || sender != c.SenderUid || (receiver != 0 && receiver != c.ReceiverUid) || currency != constant.WalletCurrency || uint32(asset) != constant.WalletAssetCurrency {
		return errors.New("funding business does not match trusted routing")
	}
	if EventType(e) != constant.WalletEventEnvelopePay && (amount == 0 || amount > math.MaxInt64) {
		return errors.New("invalid funding amount")
	}
	return nil
}

// validEnvelopeScope核验资金事件中的固定范围，定向名单不能由消息调用方另行指定。
func validEnvelopeScope(c *mq.FundingConversation, v *pb.RedEnvelopeMsg) bool {
	if c.ConvType == constant.ConversationTypePrivate {
		return uint32(v.ReceiverType) == constant.EnvelopePrivate && v.TotalCount == 1
	}
	switch uint32(v.ReceiverType) {
	case constant.EnvelopeGroupAll:
		return c.ReceiverUid == 0 && v.TotalCount > 0 && v.TotalCount <= constant.EnvelopeMaximumShares
	case constant.EnvelopeGroupSelected:
		return v.TotalCount == 1 && c.ReceiverUid != 0 && c.ReceiverUid != c.SenderUid
	default:
		return false
	}
}

// Message由存储服务按事实类型确定消息来源、正文与路由，生产者不能指定SEQ/可见性/未读策略。
func Message(e *mq.MQFundingEvent) (*pb.Message, error) {
	if err := Validate(e); err != nil {
		return nil, err
	}
	c := e.Conversation
	m := &pb.Message{ConvId: c.ConvId, ConvType: c.ConvType, SenderUid: c.SenderUid, ReceiverUid: c.ReceiverUid, Source: pb.MsgSource_MSG_SOURCE_SYSTEM}
	if c.ConvType == constant.ConversationTypeGroup && EventType(e) != constant.WalletEventEnvelopePay {
		m.VisibilityScope = 1
	}
	var body proto.Message
	switch EventType(e) {
	case constant.WalletEventEnvelopePay:
		body = e.GetEnvelopePaid()
		m.MsgType = pb.MsgType_MSG_TYPE_RED_ENVELOPE
		m.Source = pb.MsgSource_MSG_SOURCE_USER
		m.SentTs = e.GetEnvelopePaid().PaidTs
	case constant.WalletEventEnvelopeClaim:
		body = e.GetEnvelopeClaimed()
		m.MsgType = pb.MsgType_MSG_TYPE_RED_ENVELOPE_CLAIM
		m.SentTs = e.GetEnvelopeClaimed().ClaimedTs
	case constant.WalletEventEnvelopeReturn:
		body = e.GetEnvelopeReturned()
		m.MsgType = pb.MsgType_MSG_TYPE_RED_ENVELOPE_REFUND
		m.SentTs = e.GetEnvelopeReturned().FinishedTs
	case constant.WalletEventTransferPay:
		body = e.GetTransferPaid()
		m.MsgType = pb.MsgType_MSG_TYPE_TRANSFER
		m.Source = pb.MsgSource_MSG_SOURCE_USER
		m.SentTs = e.GetTransferPaid().CreatedTs
	case constant.WalletEventTransferReceive:
		body = e.GetTransferReceived()
		m.MsgType = pb.MsgType_MSG_TYPE_TRANSFER_RECEIVED
		m.SentTs = e.GetTransferReceived().ReceivedTs
	case constant.WalletEventTransferReturn:
		body = e.GetTransferReturned()
		m.MsgType = pb.MsgType_MSG_TYPE_TRANSFER_REFUND
		m.SentTs = e.GetTransferReturned().RefundedTs
	}
	if m.Source == pb.MsgSource_MSG_SOURCE_USER {
		m.SenderName, m.SenderAvatar = c.SenderName, c.SenderAvatar
	}
	data, err := sonic.Marshal(body)
	if err != nil {
		return nil, err
	}
	m.Body = data
	return m, nil
}

type snapshot struct {
	Kind string `json:"kind"`
	Data string `json:"data"`
}

func Encode(message proto.Message, kind string) (string, error) {
	b, err := (proto.MarshalOptions{Deterministic: true}).Marshal(message)
	if err != nil {
		return "", err
	}
	return sonic.MarshalString(snapshot{Kind: kind, Data: base64.StdEncoding.EncodeToString(b)})
}
func Decode(payload string, message proto.Message, kind string) error {
	var data snapshot
	if err := sonic.UnmarshalString(payload, &data); err != nil {
		return err
	}
	if data.Kind != kind {
		return errors.New("funding snapshot route mismatch")
	}
	b, err := base64.StdEncoding.DecodeString(data.Data)
	if err != nil {
		return err
	}
	if err := proto.Unmarshal(b, message); err != nil {
		return fmt.Errorf("decode funding snapshot: %w", err)
	}
	return nil
}
func Hash(e *mq.MQFundingEvent) (string, error) {
	if err := Validate(e); err != nil {
		return "", err
	}
	b, err := (proto.MarshalOptions{Deterministic: true}).Marshal(e)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// Audience只为个人差异落白名单；群红包出资卡片共享，不按成员数量写扩散。
func Audience(e *mq.MQFundingEvent) []uint64 {
	if e.Conversation.ConvType != constant.ConversationTypeGroup || EventType(e) == constant.WalletEventEnvelopePay {
		return nil
	}
	users := []uint64{e.Conversation.SenderUid}
	if uid := e.Conversation.ReceiverUid; EventType(e) != constant.WalletEventEnvelopeReturn && uid != 0 && uid != users[0] {
		users = append(users, uid)
	}
	return users
}
