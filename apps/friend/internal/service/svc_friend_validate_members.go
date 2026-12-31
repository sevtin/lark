package service

import (
	"context"

	"lark/apps/internal/convaccess"

	pb "lark/pkg/proto/pb_friend"
)

// ValidateMembers只查询显式目标，不承担群消息接收成员展开。
func (s *friendService) ValidateMembers(ctx context.Context, req *pb.ValidateMembersReq) (*pb.ValidateMembersResp, error) {
	access, err := s.Access(ctx, &pb.AccessReq{Uid: req.Uid, ConvId: req.ConvId, ConvType: req.ConvType})
	if err != nil {
		return nil, err
	}
	resp := &pb.ValidateMembersResp{Code: access.Code, Msg: access.Msg}
	if resp.Code != 0 {
		return resp, nil
	}
	members, err := convaccess.FindMembers(ctx, s.members, req.ConvId, req.MemberUids)
	if err != nil {
		return nil, err
	}
	resp.Data = members
	return resp, nil
}
