package service

import (
	"context"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/pkg/constant"
	"lark/pkg/msgpolicy"
	pb "lark/pkg/proto/pb_history"
)

// messageMetadataPageSize 限制内部元数据查询单次返回的消息条数。
const messageMetadataPageSize = 500

func (s *MessageQueryService) MessageMetadata(ctx context.Context, req *pb.MessageMetadataReq) (*pb.MessageMetadataResp, error) {
	if req == nil || req.Uid <= 0 || req.ConvId == 0 || req.ConvType < constant.ConversationTypePrivate || req.ConvType > constant.ConversationTypeChannel || len(req.Seqs) > messageMetadataPageSize {
		return nil, status.Error(codes.InvalidArgument, "invalid message metadata query")
	}
	data := new(pb.MessageMetadataData)
	var err error
	if len(req.Seqs) > 0 {
		data.Items, err = s.dependencies.Messages.FindListMetadata(ctx, req.ConvId, req.Seqs)
	} else {
		data.Items, err = s.dependencies.Messages.ListMetadata(ctx, req.ConvId, req.Before, req.Lower, req.High, messageMetadataPageSize)
	}
	if err != nil {
		return nil, storageError("read message metadata", err)
	}
	seqs := make([]uint64, 0, len(data.Items)*2)
	rules := make([]uint64, 0, len(data.Items))
	for _, row := range data.Items {
		seqs = append(seqs, row.MsgSeq)
		if row.RefSeq > 0 {
			seqs = append(seqs, row.RefSeq)
		}
		if msgpolicy.RequiresAudience(req.ConvType, row.VisibilityScope) || row.UnreadMode == msgpolicy.UnreadSelectedVisible {
			rules = append(rules, row.MsgSeq)
		}
	}
	jobs, ctx := errgroup.WithContext(ctx)
	jobs.Go(func() error {
		var err error
		data.DeletedSeqs, err = s.dependencies.Deletes.FindDeleted(ctx, req.ConvId, uint64(req.Uid), seqs)
		return err
	})
	if len(rules) > 0 {
		jobs.Go(func() error {
			var err error
			data.Audiences, err = s.dependencies.Rules.FindAudience(ctx, req.ConvId, uint64(req.Uid), rules)
			return err
		})
	}
	if err := jobs.Wait(); err != nil {
		return nil, storageError("read personal message visibility", err)
	}
	return &pb.MessageMetadataResp{Data: data}, nil
}
