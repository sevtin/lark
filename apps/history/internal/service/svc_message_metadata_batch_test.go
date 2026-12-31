package service_test

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/apps/history/testutil"
	"lark/domain/query"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_history"
)

type batchCandidates struct{ err error }

func (m batchCandidates) Candidates(_ context.Context, uid uint64, positions []*dto.MessagePosition) ([]*query.PreviewCandidate, error) {
	if uid != 42 || len(positions) != 3 || positions[0].ConvId != 9 || positions[1].ConvId != 10 || positions[2].ConvId != 11 {
		return nil, errors.New("wrong identity or positions")
	}
	target := uint32(0)
	return []*query.PreviewCandidate{
		{Message: dto.ListMessage{ConvId: 9, MsgSeq: 6, RefSeq: 5, MsgType: 11, VisibilityScope: 1}, RefDeleted: true},
		{Message: dto.ListMessage{ConvId: 10, MsgSeq: 6, VisibilityScope: 1}, UnreadTarget: &target},
		{Message: dto.ListMessage{ConvId: 11, MsgSeq: 6, VisibilityScope: 1}, UnreadTarget: &target},
	}, m.err
}

func batchMetadataRequest() *pb.MessageMetadataBatchReq {
	return &pb.MessageMetadataBatchReq{Uid: 42, Targets: []*pb.MessageMetadataTarget{
		{ConvId: 9, ConvType: 2, Seqs: []uint64{6}, Lower: 4, High: 8},
		{ConvId: 10, ConvType: 3, Seqs: []uint64{6}, High: 8},
		{ConvId: 11, ConvType: 1, Seqs: []uint64{6}, High: 8},
	}}
}

func TestBatchMetadataIsolatesConversationsAndPreservesRecallVisibility(t *testing.T) {
	client := testutil.NewMessageQueryClient(t, testutil.MessageQueryDependencies{
		Previews: batchCandidates{},
	})
	resp, err := client.MessageMetadataBatch(t.Context(), batchMetadataRequest())
	if err != nil {
		t.Fatal(err)
	}
	entries := resp.GetData()
	if len(entries) != 3 || entries[0].ConvId != 9 || entries[1].ConvId != 10 || entries[2].ConvId != 11 {
		t.Fatalf("result positions changed: %v", entries)
	}
	if len(entries[0].Data.DeletedSeqs) != 1 || entries[0].Data.DeletedSeqs[0] != 5 || len(entries[0].Data.Audiences) != 0 ||
		len(entries[1].Data.DeletedSeqs) != 0 || len(entries[1].Data.Audiences) != 1 ||
		len(entries[2].Data.DeletedSeqs) != 0 || len(entries[2].Data.Audiences) != 0 {
		t.Fatalf("visibility leaked across conversations with equal SEQs: %v", entries)
	}
	failing := testutil.NewMessageQueryClient(t, testutil.MessageQueryDependencies{Previews: batchCandidates{err: errors.New("metadata unavailable")}})
	if resp, err := failing.MessageMetadataBatch(t.Context(), batchMetadataRequest()); status.Code(err) != codes.Internal || resp != nil {
		t.Fatalf("storage failure produced usable visibility: %v %v", resp, err)
	}
}

func TestBatchMetadataRejectsUnboundedAndInvalidPositionsBeforeStorage(t *testing.T) {
	client := testutil.NewMessageQueryClient(t, testutil.MessageQueryDependencies{})
	for _, change := range []func(*pb.MessageMetadataBatchReq){
		func(r *pb.MessageMetadataBatchReq) { r.Uid = 0 },
		func(r *pb.MessageMetadataBatchReq) { r.Targets[0] = nil },
		func(r *pb.MessageMetadataBatchReq) { r.Targets[0].ConvType = 4 },
		func(r *pb.MessageMetadataBatchReq) { r.Targets[1].ConvId = 9 },
		func(r *pb.MessageMetadataBatchReq) { r.Targets[0].Seqs = nil },
		func(r *pb.MessageMetadataBatchReq) { r.Targets[0].Seqs = []uint64{6, 6} },
		func(r *pb.MessageMetadataBatchReq) { r.Targets[0].Lower = 6 },
		func(r *pb.MessageMetadataBatchReq) { r.Targets[0].High = 5 },
		func(r *pb.MessageMetadataBatchReq) { r.Targets = make([]*pb.MessageMetadataTarget, 501) },
		func(r *pb.MessageMetadataBatchReq) { r.Targets[0].Seqs = make([]uint64, 501) },
	} {
		req := batchMetadataRequest()
		change(req)
		if _, err := client.MessageMetadataBatch(t.Context(), req); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("invalid request reached storage: %v", err)
		}
	}
	resp, err := client.MessageMetadataBatch(t.Context(), &pb.MessageMetadataBatchReq{Uid: 42})
	if err != nil || len(resp.GetData()) != 0 {
		t.Fatalf("empty batch queried storage: %v %v", resp, err)
	}
}
