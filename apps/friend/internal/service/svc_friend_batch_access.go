package service

import (
	"context"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/pkg/msgforward"
	frienddto "lark/pkg/proto/dto_friend"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_friend"
)

func (s *friendService) BatchAccess(ctx context.Context, req *pb.BatchAccessReq) (*pb.BatchAccessResp, error) {
	if req == nil || req.Uid <= 0 || req.ConvType != 1 || len(req.ConvIds) == 0 || len(req.ConvIds) > msgforward.BatchSize {
		return nil, status.Error(codes.InvalidArgument, "invalid batch private access request")
	}
	var conversations, members []*dto.Access
	jobs, queryCtx := errgroup.WithContext(ctx)
	jobs.Go(func() error {
		var err error
		conversations, err = s.conversations.FindAccess(queryCtx, req.ConvIds)
		return err
	})
	jobs.Go(func() error {
		var err error
		members, err = s.members.FindAccess(queryCtx, req.ConvIds, uint64(req.Uid))
		return err
	})
	if err := jobs.Wait(); err != nil {
		return nil, status.Errorf(codes.Internal, "batch private access: %v", err)
	}
	byID := make(map[uint64]*dto.Access, len(members))
	for _, m := range members {
		byID[m.ConvId] = m
	}
	peers := make([]uint64, 0, len(conversations))
	resp := &pb.BatchAccessResp{}
	uid := uint64(req.Uid)
	for _, conv := range conversations {
		member := byID[conv.ConvId]
		if conv.ConvType != 1 || member == nil || member.MemberUid != uid || conv.PrivateUidLow == 0 || conv.PrivateUidHigh == 0 || (conv.PrivateUidLow != uid && conv.PrivateUidHigh != uid) {
			continue
		}
		conv.MemberUid = uid
		conv.Role = member.Role
		conv.AdminRights = member.AdminRights
		conv.BannedRights = member.BannedRights
		conv.BannedUntilTs = member.BannedUntilTs
		conv.MinVisibleSeq = member.MinVisibleSeq
		conv.MemberClearSeq = member.MemberClearSeq
		conv.Alias = member.Alias
		conv.JoinVer = member.JoinVer
		peer := conv.PrivateUidLow
		if peer == uid {
			peer = conv.PrivateUidHigh
		}
		if peer != uid {
			peers = append(peers, peer)
		}
		resp.Data = append(resp.Data, conv)
	}
	if len(peers) == 0 {
		return resp, nil
	}
	var relations []*frienddto.Friend
	var blocks []*frienddto.UserBlock
	sending, sendingCtx := errgroup.WithContext(ctx)
	sending.Go(func() error {
		var err error
		relations, err = s.friends.FindSending(sendingCtx, uid, peers)
		return err
	})
	sending.Go(func() error {
		var err error
		blocks, err = s.blocks.FindSendingBlocks(sendingCtx, uid, peers)
		return err
	})
	if err := sending.Wait(); err != nil {
		return nil, status.Errorf(codes.Internal, "batch private sending permissions: %v", err)
	}
	blocked := make(map[uint64]bool, len(blocks))
	blockedBy := make(map[uint64]bool, len(blocks))
	for _, block := range blocks {
		if block.Uid == uid {
			blocked[block.BlockedUid] = true
		} else {
			blockedBy[block.Uid] = true
		}
	}
	outgoing := make(map[uint64]bool, len(peers))
	incoming := make(map[uint64]string, len(peers))
	for _, r := range relations {
		if r.Uid == uid {
			outgoing[r.FriendUid] = true
		} else if r.FriendUid == uid {
			incoming[r.Uid] = r.Remark
		}
	}
	for _, conv := range resp.Data {
		peer := conv.PrivateUidLow
		if peer == uid {
			peer = conv.PrivateUidHigh
		}
		if peer == uid {
			continue
		}
		remark, ok := incoming[peer]
		conv.PrivateSendBlocked = !outgoing[peer] || !ok
		conv.PrivateBlocked = blocked[peer]
		conv.PrivateBlockedBy = blockedBy[peer]
		conv.ReceiverRemark = remark
	}
	return resp, nil
}
