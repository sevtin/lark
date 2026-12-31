package service

import (
	"context"

	pb "lark/pkg/proto/pb_conversation"
)

func (s *conversationService) MarkUnread(ctx context.Context, req *pb.MarkUnreadReq) (*pb.MarkUnreadResp, error) {
	data, code, message, err := s.updateSettings(ctx, req.Uid, req.ConvId, req.ConvType, map[string]any{"unread_mark": uint32(1)})
	if err != nil {
		return nil, err
	}
	return &pb.MarkUnreadResp{Code: code, Msg: message, Data: data}, nil
}
