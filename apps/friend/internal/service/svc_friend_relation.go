package service

import (
	"context"
	"errors"

	pb "lark/pkg/proto/pb_friend"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"
)

func (s *friendService) loadRelation(ctx context.Context, req *pb.RelationReq) (*pb.RelationResp, error) {
	data := new(pb.RelationData)
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(3)
	g.Go(func() error {
		row, err := s.friends.Get(ctx, uint64(req.Uid), req.TargetUid)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err == nil {
			data.IsFriend = row.DeletedTs == 0
		}
		return err
	})
	g.Go(func() error {
		row, err := s.blocks.Get(ctx, uint64(req.Uid), req.TargetUid)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err == nil {
			data.Blocked = row.DeletedTs == 0
		}
		return err
	})
	g.Go(func() error {
		row, err := s.blocks.Get(ctx, req.TargetUid, uint64(req.Uid))
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err == nil {
			data.BlockedBy = row.DeletedTs == 0
		}
		return err
	})
	if err := g.Wait(); err != nil {
		return nil, status.Errorf(codes.Internal, "query friend relation: %v", err)
	}
	return &pb.RelationResp{Data: data}, nil
}

func (s *friendService) Relation(ctx context.Context, req *pb.RelationReq) (*pb.RelationResp, error) {
	key, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode relation cache key: %v", err)
	}
	resp := new(pb.RelationResp)
	if err := s.cache.Read(ctx, "friend", "Relation:"+string(key), resp, func(loadCtx context.Context) (any, error) { return s.loadRelation(loadCtx, req) }); err != nil {
		return nil, status.Errorf(codes.Internal, "query friend relation: %v", err)
	}
	return resp, nil
}
