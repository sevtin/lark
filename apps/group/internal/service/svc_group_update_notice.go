package service

import (
	"context"
	"errors"

	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"
)

func (s *groupService) updateNotice(ctx context.Context, req *pb.UpdateNoticeReq) (*pb.UpdateNoticeResp, error) {
	now := uint64(s.nowMillis())
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin UpdateNotice: %v", err)
	}
	defer xmysql.Rollback(tx)
	conv, err := s.conversations.LockTx(ctx, tx, req.ConvId)
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && (conv.ConvType != constant.ConversationTypeGroup || conv.ConvStatus != constant.ConversationStatusActive) {
		return &pb.UpdateNoticeResp{Code: constant.GROUP_RESULT_NOT_FOUND, Msg: "群不存在或已解散"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock UpdateNotice group: %v", err)
	}
	actor, err := s.members.GetTx(ctx, tx, req.ConvId, uint64(req.Uid))
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && actor.MemberStatus != constant.ConversationMemberActive {
		return &pb.UpdateNoticeResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "不是有效群成员"}, nil
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock UpdateNotice actor: %v", err)
	}
	if !canManage(actor, constant.ConversationAdminEditInfo) {
		return &pb.UpdateNoticeResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有操作权限"}, nil
	}
	row, err := s.notices.GetTx(ctx, tx, req.ConvId)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, status.Errorf(codes.Internal, "lock group notice: %v", err)
	}
	if row == nil {
		if req.ExpectedVer != 0 {
			return &pb.UpdateNoticeResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "公告版本冲突"}, nil
		}
		row = &dto.GroupNotice{NoticeId: uint64(xsnowflake.NewSnowflakeID()), ConvId: req.ConvId, Ver: 1, CreatedTs: now}
		err = s.notices.CreateTx(ctx, tx, &po.GroupNotice{NoticeId: row.NoticeId, ConvId: req.ConvId, Content: req.Content, PublisherUid: uint64(req.Uid), Ver: 1, CreatedTs: now, UpdatedTs: now})
	} else {
		if req.ExpectedVer != row.Ver {
			return &pb.UpdateNoticeResp{Code: constant.GROUP_RESULT_CONFLICT, Msg: "公告版本冲突"}, nil
		}
		row.Ver++
		err = s.notices.UpdateTx(ctx, tx, req.ConvId, map[string]any{"content": req.Content, "publisher_uid": req.Uid, "ver": row.Ver, "updated_ts": now})
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "update group notice: %v", err)
	}
	row.Content = req.Content
	row.PublisherUid = uint64(req.Uid)
	row.UpdatedTs = now
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit UpdateNotice: %v", err)
	}
	return &pb.UpdateNoticeResp{Data: row}, nil
}

func (s *groupService) UpdateNotice(ctx context.Context, req *pb.UpdateNoticeReq) (*pb.UpdateNoticeResp, error) {
	ticket, err := s.cache.Invalidate(ctx, "group")
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "invalidate group update_notice: %v", err)
	}
	defer s.scheduleCacheDelete(ticket)
	return s.updateNotice(ctx, req)
}
