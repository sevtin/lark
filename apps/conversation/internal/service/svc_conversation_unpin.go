package service

import (
	"context"

	pb "lark/pkg/proto/pb_conversation"
)

func (s *conversationService) Unpin(ctx context.Context, req *pb.UnpinReq) (*pb.UnpinResp, error) {
	data, code, message, err := s.updateSettings(ctx, req.Uid, req.ConvId, req.ConvType, map[string]any{"pinned_order": uint32(0)})
	if err != nil {
		return nil, err
	}
	return &pb.UnpinResp{Code: code, Msg: message, Data: data}, nil
}
