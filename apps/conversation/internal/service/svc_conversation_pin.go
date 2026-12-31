package service

import (
	"context"

	pb "lark/pkg/proto/pb_conversation"
)

func (s *conversationService) Pin(ctx context.Context, req *pb.PinReq) (*pb.PinResp, error) {
	data, code, message, err := s.updateSettings(ctx, req.Uid, req.ConvId, req.ConvType, map[string]any{"pinned_order": uint32(1)})
	if err != nil {
		return nil, err
	}
	return &pb.PinResp{Code: code, Msg: message, Data: data}, nil
}
