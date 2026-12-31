package service

import (
	"context"

	pb "lark/pkg/proto/pb_conversation"
)

func (s *conversationService) Unmute(ctx context.Context, req *pb.UnmuteReq) (*pb.UnmuteResp, error) {
	data, code, message, err := s.updateSettings(ctx, req.Uid, req.ConvId, req.ConvType, map[string]any{"mute_until_ts": uint64(0)})
	if err != nil {
		return nil, err
	}
	return &pb.UnmuteResp{Code: code, Msg: message, Data: data}, nil
}
