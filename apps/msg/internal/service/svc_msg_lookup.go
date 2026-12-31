package service

import (
	"context"
	"errors"
	"fmt"

	"go.uber.org/fx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	friend_client "lark/apps/friend/client"
	group_client "lark/apps/group/client"
	"lark/apps/internal/convaccess"
	userclient "lark/apps/user/client"
	"lark/domain/cache"
	"lark/domain/repo"
	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_msg"
)

type ReadDependencies struct {
	fx.In
	BatchPublisher BatchPublisher
	User           userclient.UserClient
	Friend         friend_client.FriendClient
	Group          group_client.GroupClient
	Heads          repo.MessageCommitHeadRepository
	MessageCache   cache.MessageCache
	Messages       repo.MessageRepository
	Rules          repo.MessageUserRuleRepository
	State          repo.ServiceStateRepository
	Receipts       repo.MessageRequestReceiptRepository
	Deletes        repo.MessageUserDeleteRepository
}
type messageReader struct {
	routing    *convaccess.Router
	messages   cache.MessageCache
	repository repo.MessageRepository
	rules      repo.MessageUserRuleRepository
	deletes    repo.MessageUserDeleteRepository
}

type messageLookupReq struct {
	ConvType uint32
	Uid      int64
	ConvId   uint64
	MsgSeq   uint64
}
type messageLookupResp struct {
	Code int32
	Msg  string
	Data *pb.Message
}

func (s *messageReader) access(ctx context.Context, uid int64, convID uint64, convType uint32) (*dto.Access, error) {
	resp, err := s.routing.Access(ctx, uid, convID, convType)
	if err != nil {
		return nil, fmt.Errorf("query conversation access: %w", err)
	}
	if resp.Code != 0 {
		return nil, status.Error(codes.PermissionDenied, resp.Msg)
	}
	return resp.Data, nil
}
func (s *messageReader) checkVisibility(ctx context.Context, a *dto.Access, uid uint64, m *pb.Message) error {
	if m == nil || !msgpolicy.InHistory(a, m.MsgSeq) || m.Status != pb.MsgStatus_MSG_STATUS_NORMAL {
		return status.Error(codes.NotFound, "消息不可见或已撤回")
	}
	hidden, err := s.deletes.Exists(ctx, m.ConvId, m.MsgSeq, uid)
	if err != nil {
		return err
	}
	if hidden {
		return status.Error(codes.NotFound, "消息已对本人删除")
	}
	// 引用撤回提示时同样检查原消息，避免绕过清空、入群边界及个人删除。
	origin := msgpolicy.MessageOrigin(m.MsgSeq, uint32(m.MsgType), m.RefSeq)
	if origin != m.MsgSeq {
		if !msgpolicy.InHistoryRange(m.MsgSeq, origin, msgpolicy.AccessHistoryLower(a), uint32(m.Status)) {
			return status.Error(codes.NotFound, "原消息不在历史范围内")
		}
		hidden, err := s.deletes.Exists(ctx, m.ConvId, origin, uid)
		if err != nil {
			return err
		}
		if hidden {
			return status.Error(codes.NotFound, "原消息已对本人删除")
		}
	}
	if msgpolicy.RequiresAudience(a.ConvType, m.VisibilityScope) {
		allowed, err := s.rules.Exists(ctx, m.ConvId, m.MsgSeq, uid)
		if err != nil {
			return err
		}
		if !allowed {
			return status.Error(codes.PermissionDenied, "消息不在可见范围内")
		}
	}
	return nil
}
func storageError(err error) error {
	if errors.Is(err, context.Canceled) {
		return status.FromContextError(context.Canceled).Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(context.DeadlineExceeded).Err()
	}
	return status.Errorf(codes.Internal, "message storage operation: %v", err)
}

func (s *messageReader) lookup(ctx context.Context, req *messageLookupReq) (*messageLookupResp, error) {
	resp := new(messageLookupResp)
	a, err := s.access(ctx, req.Uid, req.ConvId, req.ConvType)
	if err != nil {
		if status.Code(err) == codes.PermissionDenied {
			resp.Code = constant.MSG_RESULT_PERMISSION_DENIED
			resp.Msg = status.Convert(err).Message()
			return resp, nil
		}
		return nil, err
	}
	m, err := s.messages.Get(ctx, req.ConvId, req.MsgSeq)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		resp.Code = constant.MSG_RESULT_NOT_FOUND
		resp.Msg = "消息不存在"
		return resp, nil
	}
	if err != nil {
		return nil, storageError(err)
	}
	if err := s.checkVisibility(ctx, a, uint64(req.Uid), m); err != nil {
		switch status.Code(err) {
		case codes.NotFound, codes.PermissionDenied:
			resp.Code = constant.MSG_RESULT_PERMISSION_DENIED
			resp.Msg = status.Convert(err).Message()
			return resp, nil
		default:
			return nil, storageError(err)
		}
	}
	resp.Data = m
	return resp, nil
}

// lookupForward 由服务端定位SEQ及类型，再使用原有实时成员和消息可见性校验。
func (s *messageReader) lookupForward(ctx context.Context, uid int64, item *pb.ForwardItem) (*messageLookupResp, error) {
	position, err := s.repository.ForwardPosition(ctx, item.ConvId, item.SrvMsgId)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return &messageLookupResp{Code: constant.MSG_RESULT_NOT_FOUND, Msg: "消息不存在"}, nil
	}
	if err != nil {
		return nil, storageError(err)
	}
	response, err := s.lookup(ctx, &messageLookupReq{Uid: uid, ConvId: position.ConvId, ConvType: position.ConvType, MsgSeq: position.MsgSeq})
	if err != nil {
		return nil, err
	}
	if response.Code == 0 && (response.Data == nil || response.Data.SrvMsgId != item.SrvMsgId) {
		return &messageLookupResp{Code: constant.MSG_RESULT_NOT_FOUND, Msg: "消息定位已变化"}, nil
	}
	return response, nil
}
