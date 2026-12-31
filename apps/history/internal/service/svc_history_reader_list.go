package service

import (
	"context"
	"math"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	dto "lark/pkg/proto/dto_msg"
	friend "lark/pkg/proto/pb_friend"
	pb "lark/pkg/proto/pb_history"
	user "lark/pkg/proto/pb_user"
)

func (s *historyService) ReaderList(ctx context.Context, req *pb.ReaderListReq) (*pb.ReaderListResp, error) {
	a, err := s.routing.ReadAccess(ctx, req.Uid, req.ConvId, req.ConvType)
	if err != nil {
		return nil, err
	}
	resp := &pb.ReaderListResp{Code: a.Code, Msg: a.Msg}
	if a.Code != 0 {
		return resp, nil
	}
	message, err := s.visibleMessage(ctx, a.Data, uint64(req.Uid), req.ConvId, req.MsgSeq)
	if err != nil {
		return nil, storageError("query reader target message", err)
	}
	if message == nil {
		return &pb.ReaderListResp{Code: constant.MSG_RESULT_NOT_FOUND, Msg: "消息不存在或不可见"}, nil
	}
	rows, err := s.dependencies.Readers.Readers(ctx, req.ConvId, req.MsgSeq, req.AfterUid, historyPageScanBudget+1)
	if err != nil {
		return nil, storageError("query message readers", err)
	}
	uids := make([]uint64, 0, len(rows))
	for _, row := range rows {
		uids = append(uids, row.Uid)
	}
	members := map[uint64]*dto.Member{}
	if len(uids) > 0 {
		result, err := s.routing.ValidateMembers(ctx, req.Uid, req.ConvId, req.ConvType, uids)
		if err != nil {
			return nil, err
		}
		if result.Code != 0 {
			return &pb.ReaderListResp{Code: result.Code, Msg: result.Msg}, nil
		}
		list := result.Members
		for _, m := range list {
			members[m.MemberUid] = m
		}
	}
	data := &pb.ReaderListData{Items: make([]*pb.Reader, 0, pageLimit(req.Limit))}
	for i, row := range rows {
		if i == historyPageScanBudget || len(data.Items) == int(pageLimit(req.Limit)) {
			data.HasMore = true
			break
		}
		data.NextUid = row.Uid
		member := members[row.Uid]
		if member == nil || row.Uid > math.MaxInt64 {
			continue
		}
		boundary := &dto.Access{ConvType: a.Data.ConvType, MinVisibleSeq: member.MinVisibleSeq, ClearSeq: a.Data.ClearSeq, MemberClearSeq: member.ClearSeq}
		if !msgpolicy.InHistory(boundary, req.MsgSeq) {
			continue
		}
		visible, err := s.isVisible(ctx, boundary, row.Uid, message)
		if err != nil {
			return nil, storageError("check reader visibility", err)
		}
		if visible {
			data.Items = append(data.Items, &pb.Reader{Uid: row.Uid, ReadSeq: row.ReadSeq})
		}
	}
	// 独立的资料和好友备注查询限流并发；取消或底层故障不伪装成空资料。
	jobs, loadCtx := errgroup.WithContext(ctx)
	jobs.SetLimit(8)
	for _, item := range data.Items {
		jobs.Go(func() error {
			r, err := s.dependencies.User.SenderDisplay(loadCtx, &user.SenderDisplayReq{Uid: int64(item.Uid)})
			if err != nil {
				return err
			}
			if r == nil {
				return status.Error(codes.Internal, "missing reader profile result")
			}
			if r.Code == constant.USER_RESULT_NOT_FOUND {
				return nil
			}
			if r.Code != 0 || r.Data == nil || r.Data.Uid != int64(item.Uid) {
				return status.Error(codes.Internal, "invalid reader profile result")
			}
			item.Nickname = r.Data.Nickname
			item.AvatarSmall = r.Data.AvatarSmall
			return nil
		})
		jobs.Go(func() error {
			if item.Uid == uint64(req.Uid) {
				return nil
			}
			r, err := s.dependencies.Friend.Detail(loadCtx, &friend.DetailReq{Uid: req.Uid, TargetUid: item.Uid})
			if err != nil {
				return err
			}
			if r == nil {
				return status.Error(codes.Internal, "missing reader remark result")
			}
			if r.Code == constant.FRIEND_RESULT_NOT_FOUND {
				return nil
			}
			if r.Code != 0 || r.Data == nil || r.Data.FriendUid != item.Uid {
				return status.Error(codes.Internal, "invalid reader remark result")
			}
			item.Remark = r.Data.Remark
			return nil
		})
	}
	if err := jobs.Wait(); err != nil {
		return nil, err
	}
	resp.Data = data
	return resp, nil
}
