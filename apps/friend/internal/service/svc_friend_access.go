package service

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	"lark/pkg/constant"
	fdto "lark/pkg/proto/dto_friend"
	pb "lark/pkg/proto/pb_friend"
)

func (s *friendService) Access(ctx context.Context, req *pb.AccessReq) (*pb.AccessResp, error) {
	resp := new(pb.AccessResp)
	if req.Uid <= 0 || req.ConvId == 0 {
		return nil, status.Error(codes.InvalidArgument, "trusted identity and conversation are required")
	}
	conv, err := s.privateAccess.Get(ctx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.MSG_RESULT_NOT_FOUND
		resp.Msg = "会话不存在"
		return resp, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query private access: %v", err)
	}
	if conv.ConvType != constant.ConversationTypePrivate || req.ConvType != conv.ConvType {
		resp.Code = constant.MSG_RESULT_INVALID_ARGUMENT
		resp.Msg = "会话类型不属于当前服务"
		return resp, nil
	}
	if conv.PrivateUidLow == 0 || conv.PrivateUidHigh == 0 || (uint64(req.Uid) != conv.PrivateUidLow && uint64(req.Uid) != conv.PrivateUidHigh) {
		resp.Code = constant.MSG_RESULT_PERMISSION_DENIED
		resp.Msg = "不是私聊参与人"
		return resp, nil
	}
	if conv.MemberUid != uint64(req.Uid) {
		resp.Code = constant.MSG_RESULT_PERMISSION_DENIED
		resp.Msg = "不是有效会话成员"
		return resp, nil
	}
	if req.ReadOnly {
		// 读取投影不查询发送条件，也不能被误用于放行发送。
		conv.PrivateSendBlocked = true
	} else if conv.PrivateUidLow != conv.PrivateUidHigh {
		receiver := conv.PrivateUidLow
		if receiver == uint64(req.Uid) {
			receiver = conv.PrivateUidHigh
		}
		var mutual bool
		var remark string
		var blocks []*fdto.UserBlock
		jobs, loadCtx := errgroup.WithContext(ctx)
		jobs.Go(func() error {
			var err error
			if req.IncludeRemark {
				mutual, remark, err = s.friends.SendingRelation(loadCtx, uint64(req.Uid), receiver)
			} else {
				mutual, err = s.friends.IsMutual(loadCtx, conv.PrivateUidLow, conv.PrivateUidHigh)
			}
			if err != nil {
				return fmt.Errorf("query private sending friendship: %w", err)
			}
			return nil
		})
		jobs.Go(func() error {
			var err error
			blocks, err = s.blocks.FindSendingBlocks(loadCtx, uint64(req.Uid), []uint64{receiver})
			if err != nil {
				return fmt.Errorf("query private sending blacklists: %w", err)
			}
			return nil
		})
		if err := jobs.Wait(); err != nil {
			return nil, status.Errorf(codes.Internal, "query private sending permissions: %v", err)
		}
		conv.PrivateSendBlocked = !mutual
		conv.ReceiverRemark = remark
		for _, block := range blocks {
			if block.Uid == uint64(req.Uid) {
				conv.PrivateBlocked = true
			} else {
				conv.PrivateBlockedBy = true
			}
		}
	}
	resp.Data = conv
	return resp, nil
}
