package service

import (
	"context"
	"testing"

	"google.golang.org/grpc"

	friendclient "lark/apps/friend/client"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_msg"
	friend "lark/pkg/proto/pb_friend"
	pb "lark/pkg/proto/pb_msg"
)

type blacklistAccessClient struct {
	friendclient.FriendClient
	blockedBy bool
	blocked   bool
}

func (c blacklistAccessClient) Access(_ context.Context, req *friend.AccessReq, _ ...grpc.CallOption) (*friend.AccessResp, error) {
	return &friend.AccessResp{Data: &dto.Access{
		ConvId: req.ConvId, ConvType: 1, MemberUid: uint64(req.Uid), MemberVer: 1,
		PrivateUidLow: 42, PrivateUidHigh: 43, PrivateBlockedBy: c.blockedBy, PrivateBlocked: c.blocked,
	}}, nil
}

func TestPrivateBlacklistRejectsBeforePublishingAndAllowsAfterUnblock(t *testing.T) {
	for _, flags := range [][2]bool{{true, false}, {false, true}, {true, true}, {false, false}} {
		blocked, blockedBy := flags[0], flags[1]
		producer := new(publisher)
		s := NewMsgService(ReadDependencies{
			User: senderClient{}, State: commandEpoch{},
			Friend: blacklistAccessClient{blockedBy: blockedBy, blocked: blocked}, Receipts: missingReceipt{},
		}, producer)
		resp, err := s.Send(t.Context(), &pb.SendReq{
			Uid: 42, ConvId: 9, ConvType: 1, CliMsgId: "550e8400-e29b-41d4-a716-446655440000",
			MsgType: pb.MsgType_MSG_TYPE_TEXT, Body: `{"content":"hello"}`,
		})
		if err != nil {
			t.Fatal(err)
		}
		if blocked || blockedBy {
			message := "对方拒绝接收你的消息"
			if blocked {
				message = "你已将对方加入黑名单，无法发送消息"
			}
			if resp.Code != constant.MSG_RESULT_PERMISSION_DENIED || resp.Msg != message || producer.called != 0 {
				t.Fatalf("blocked message published or misleading result: %v calls=%d", resp, producer.called)
			}
		} else if resp.Code != 0 || !resp.GetData().GetAccepted() || producer.called != 1 {
			t.Fatalf("unblocked message rejected: %v calls=%d", resp, producer.called)
		}
	}
}
