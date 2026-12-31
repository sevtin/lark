package service

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc"
	group "lark/pkg/proto/dto_group"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_history"
)

type previewBatchClient struct {
	pb.MessageQueryServiceClient
	read func(*pb.MessageMetadataBatchReq) (*pb.MessageMetadataBatchResp, error)
}

func (c previewBatchClient) MessageMetadataBatch(_ context.Context, req *pb.MessageMetadataBatchReq, _ ...grpc.CallOption) (*pb.MessageMetadataBatchResp, error) {
	return c.read(req)
}

func previewTestSource(id uint64) *conversationSource {
	return &conversationSource{
		info: &group.ConversationListInfo{ConvId: id, ConvType: 2}, settings: &group.ConversationListSettings{ClearSeq: 3},
		head: &dto.CommitPosition{MsgSeq: 6},
		pointers: []*dto.SummaryPointer{
			{MsgSeq: 5, VisibleFromSeq: 5}, {MsgSeq: 6, VisibleFromSeq: 6},
			{MsgSeq: 6, VisibleFromSeq: 6}, {MsgSeq: 2, VisibleFromSeq: 2},
		},
	}
}

func TestPreviewMetadataBoundsTotalCandidatesAndDeduplicatesViews(t *testing.T) {
	views := make([]*conversationSource, 0, conversationScanBatchSize+1)
	for id := uint64(1); id <= conversationScanBatchSize; id++ {
		views = append(views, previewTestSource(id))
	}
	views = append(views, views[0])
	calls := 0
	s := &conversationService{query: QueryDependencies{History: previewBatchClient{read: func(req *pb.MessageMetadataBatchReq) (*pb.MessageMetadataBatchResp, error) {
		calls++
		if req.Uid != 42 || len(req.Targets) != conversationPreviewBatchSize/2 {
			t.Fatalf("unexpected batch: %v", req)
		}
		data := make([]*pb.MessageMetadataEntry, 0)
		for _, target := range req.Targets {
			if target.Lower != 3 || target.High != 6 || len(target.Seqs) != 2 || target.Seqs[0] != 5 || target.Seqs[1] != 6 {
				t.Fatalf("lost bounds or failed to remove duplicate/out-of-range pointers: %v", target)
			}
			data = append(data, &pb.MessageMetadataEntry{ConvId: target.ConvId, Data: &pb.MessageMetadataData{
				Items: []*dto.ListMessage{{ConvId: target.ConvId, MsgSeq: 6}},
			}})
		}
		return &pb.MessageMetadataBatchResp{Data: data}, nil
	}}}}
	rows, err := s.previewMetadata(t.Context(), 42, views)
	if err != nil || calls != 2 || len(rows) != conversationScanBatchSize {
		t.Fatalf("1000 candidate positions should use two bounded requests: calls=%d results=%d err=%v", calls, len(rows), err)
	}
	for _, v := range views {
		if rows[v.info.ConvId].Items[0].ConvId != v.info.ConvId {
			t.Fatal("candidate response was assigned to another conversation")
		}
	}
}

func TestPreviewMetadataRejectsMissingOrMismatchedResponses(t *testing.T) {
	fault := errors.New("history unavailable")
	for _, response := range []struct {
		resp *pb.MessageMetadataBatchResp
		err  error
	}{
		{nil, fault}, {nil, nil}, {&pb.MessageMetadataBatchResp{}, nil},
		{&pb.MessageMetadataBatchResp{Data: []*pb.MessageMetadataEntry{{ConvId: 10, Data: &pb.MessageMetadataData{}}}}, nil},
		{&pb.MessageMetadataBatchResp{Data: []*pb.MessageMetadataEntry{{ConvId: 9, Data: &pb.MessageMetadataData{
			Items: []*dto.ListMessage{{ConvId: 10, MsgSeq: 6}},
		}}}}, nil},
	} {
		s := &conversationService{query: QueryDependencies{History: previewBatchClient{read: func(*pb.MessageMetadataBatchReq) (*pb.MessageMetadataBatchResp, error) {
			return response.resp, response.err
		}}}}
		if _, err := s.previewMetadata(t.Context(), 42, []*conversationSource{previewTestSource(9)}); err == nil {
			t.Fatal("invalid candidate response accepted")
		} else if response.err != nil && !errors.Is(err, response.err) {
			t.Fatalf("lost RPC failure: %v", err)
		}
	}
}
