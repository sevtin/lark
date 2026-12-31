package pb_msg

import (
	"encoding/base64"
	"strconv"
	"testing"

	"github.com/bytedance/sonic"
	"google.golang.org/protobuf/proto"
)

func TestFinancialMessageRoundTrip(t *testing.T) {
	const (
		eventID uint64 = 9_223_372_036_854_775_807
		amount  uint64 = 9_007_199_254_740_993 // 超出JavaScript安全整数范围。
	)
	tests := []struct {
		name        string
		typ         MsgType
		body        proto.Message
		amountField string
	}{
		{
			name: "red_envelope",
			typ:  MsgType_MSG_TYPE_RED_ENVELOPE,
			body: &RedEnvelopeMsg{
				EventId: eventID, EnvelopeId: 101, SenderUid: 10,
				EnvelopeType: RedEnvelopeType_RED_ENVELOPE_TYPE_RANDOM,
				ReceiverType: RedEnvelopeReceiverType_RED_ENVELOPE_RECEIVER_TYPE_GROUP,
				AssetType:    WalletAssetType_WALLET_ASSET_TYPE_CURRENCY,
				Currency:     "CNY", TotalCount: 2, Wishing: "恭喜发财", PaidTs: 1000, ExpiresTs: 2000,
			},
		},
		{
			name: "red_envelope_claim",
			typ:  MsgType_MSG_TYPE_RED_ENVELOPE_CLAIM,
			body: &RedEnvelopeClaimMsg{
				EventId: eventID, EnvelopeId: 101, ClaimId: 201, SenderUid: 10, ReceiverUid: 20,
				AssetType: WalletAssetType_WALLET_ASSET_TYPE_CURRENCY,
				Currency:  "CNY", Amount: amount, ClaimedTs: 1100,
			},
			amountField: "amount",
		},
		{
			name: "red_envelope_refund",
			typ:  MsgType_MSG_TYPE_RED_ENVELOPE_REFUND,
			body: &RedEnvelopeRefundMsg{
				EventId: eventID, EnvelopeId: 101, SenderUid: 10,
				AssetType: WalletAssetType_WALLET_ASSET_TYPE_CURRENCY,
				Currency:  "CNY", RefundedAmount: amount, RefundedCount: 1, FinishedTs: 2100,
			},
			amountField: "refunded_amount",
		},
		{
			name: "transfer",
			typ:  MsgType_MSG_TYPE_TRANSFER,
			body: &TransferMsg{
				EventId: eventID, TransferId: 301, SenderUid: 10, ReceiverUid: 20,
				AssetType: WalletAssetType_WALLET_ASSET_TYPE_CURRENCY,
				Currency:  "CNY", Amount: amount, Remark: "转账备注", CreatedTs: 1000, ExpiresTs: 2000,
			},
			amountField: "amount",
		},
		{
			name: "transfer_received",
			typ:  MsgType_MSG_TYPE_TRANSFER_RECEIVED,
			body: &TransferReceivedMsg{
				EventId: eventID, TransferId: 301, SenderUid: 10, ReceiverUid: 20,
				AssetType: WalletAssetType_WALLET_ASSET_TYPE_CURRENCY,
				Currency:  "CNY", Amount: amount, ReceivedTs: 1100,
			},
			amountField: "amount",
		},
		{
			name: "transfer_refund_receiver",
			typ:  MsgType_MSG_TYPE_TRANSFER_REFUND,
			body: &TransferRefundMsg{
				EventId: eventID, TransferId: 301, SenderUid: 10, ReceiverUid: 20,
				AssetType: WalletAssetType_WALLET_ASSET_TYPE_CURRENCY,
				Currency:  "CNY", Amount: amount, RefundType: TransferRefundType_TRANSFER_REFUND_TYPE_RECEIVER,
				RefundRequestedTs: 1100, RefundedTs: 1200,
			},
			amountField: "amount",
		},
		{
			name: "transfer_refund_timeout",
			typ:  MsgType_MSG_TYPE_TRANSFER_REFUND,
			body: &TransferRefundMsg{
				EventId: eventID, TransferId: 301, SenderUid: 10, ReceiverUid: 20,
				AssetType: WalletAssetType_WALLET_ASSET_TYPE_CURRENCY,
				Currency:  "CNY", Amount: amount, RefundType: TransferRefundType_TRANSFER_REFUND_TYPE_TIMEOUT,
				RefundRequestedTs: 2000, RefundedTs: 2100,
			},
			amountField: "amount",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			wire, err := proto.Marshal(test.body)
			if err != nil {
				t.Fatal(err)
			}
			decoded := test.body.ProtoReflect().Type().New().Interface()
			if err := proto.Unmarshal(wire, decoded); err != nil || !proto.Equal(decoded, test.body) {
				t.Fatalf("protobuf roundtrip: %v, error: %v", decoded, err)
			}
			data, err := sonic.Marshal(test.body)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := sonic.Unmarshal(data, &fields); err != nil {
				t.Fatal(err)
			}
			if fields["event_id"] != strconv.FormatUint(eventID, 10) || fields["sender_uid"] != "10" {
				t.Fatalf("IDs must remain decimal strings: %s", data)
			}
			if fields["asset_type"] != float64(WalletAssetType_WALLET_ASSET_TYPE_CURRENCY) {
				t.Fatalf("asset enum must remain numeric: %s", data)
			}
			if test.amountField != "" && fields[test.amountField] != strconv.FormatUint(amount, 10) {
				t.Fatalf("amount lost precision or string encoding: %s", data)
			}
			proto.Reset(decoded)
			if err := sonic.Unmarshal(data, decoded); err != nil || !proto.Equal(decoded, test.body) {
				t.Fatalf("JSON roundtrip: %v, error: %v", decoded, err)
			}

			// Message.body保存JSON字节，HTTP/WS传输时外层再编码为Base64。
			message := &Message{ConvId: 401, SrvMsgId: eventID - 1, MsgType: test.typ, Body: data}
			transport, err := sonic.Marshal(message)
			if err != nil {
				t.Fatal(err)
			}
			var outer map[string]any
			if err := sonic.Unmarshal(transport, &outer); err != nil {
				t.Fatal(err)
			}
			if outer["body"] != base64.StdEncoding.EncodeToString(data) {
				t.Fatalf("outer body must be Base64 JSON: %s", transport)
			}
			var restored Message
			if err := sonic.Unmarshal(transport, &restored); err != nil || !proto.Equal(message, &restored) {
				t.Fatalf("outer JSON roundtrip: %v, error: %v", &restored, err)
			}
			wire, err = proto.Marshal(&restored)
			if err != nil {
				t.Fatal(err)
			}
			var rpcMessage Message
			if err := proto.Unmarshal(wire, &rpcMessage); err != nil || !proto.Equal(message, &rpcMessage) {
				t.Fatalf("outer protobuf roundtrip: %v, error: %v", &rpcMessage, err)
			}
			proto.Reset(decoded)
			if err := sonic.Unmarshal(rpcMessage.Body, decoded); err != nil || !proto.Equal(decoded, test.body) {
				t.Fatalf("transport changed financial body: %v, error: %v", decoded, err)
			}
		})
	}
}
