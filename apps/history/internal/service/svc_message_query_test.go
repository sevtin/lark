package service_test

import (
	"context"
	"errors"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"lark/apps/history/internal/config"
	"lark/apps/history/internal/server"
	"lark/apps/history/internal/service"
	"lark/apps/history/testutil"
	"lark/domain/query"
	"lark/domain/repo"
	groupdto "lark/pkg/proto/dto_group"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_history"
	msg "lark/pkg/proto/pb_msg"
)

type queryState struct{ repo.ServiceStateRepository }

func (queryState) Epoch(context.Context) (string, error) { return "epoch", nil }

type queryHeads struct {
	repo.MessageCommitHeadRepository
	err error
}

func (r queryHeads) CommittedSeq(context.Context, uint64) (uint64, error) { return 57, r.err }

type queryCounts struct{ query.MessageCountQuery }

func (queryCounts) Positions(_ context.Context, uid uint64, ids []uint64, versionsOnly bool) (*pb.MessageSourcesData, error) {
	if uid != 42 {
		return nil, errors.New("wrong reader identity")
	}
	data := &pb.MessageSourcesData{Epoch: "epoch", Heads: []*dto.CommitPosition{{ConvId: ids[0], MsgSeq: 57}}, Reads: []*dto.ReadPosition{{ConvId: ids[0], ReadSeq: 50}}}
	if !versionsOnly {
		data.Pointers = []*dto.SummaryPointer{{ConvId: ids[0], MsgSeq: 57}}
	}
	return data, nil
}

type queryDeletes struct {
	repo.MessageUserDeleteRepository
}

func (queryDeletes) FindDeleted(_ context.Context, convID uint64, uid uint64, seqs []uint64) ([]uint64, error) {
	if convID != 9 || uid != 42 || len(seqs) != 2 || seqs[0] != 6 || seqs[1] != 5 {
		return nil, errors.New("visibility query lost its identity or recall target")
	}
	return []uint64{5}, nil
}

type queryMessages struct{ repo.MessageRepository }

func (queryMessages) FindListMetadata(_ context.Context, convID uint64, seqs []uint64) ([]*dto.ListMessage, error) {
	if convID != 9 || len(seqs) != 1 || seqs[0] != 6 {
		return nil, errors.New("wrong metadata positions")
	}
	return []*dto.ListMessage{{MsgSeq: 6, RefSeq: 5, UnreadMode: 2, VisibilityScope: 1}}, nil
}
func (queryMessages) ListMetadata(_ context.Context, convID uint64, before uint64, lower uint64, high uint64, limit int) ([]*dto.ListMessage, error) {
	if convID != 9 || before != 8 || lower != 4 || high != 10 || limit != 500 {
		return nil, errors.New("metadata cursor or bound changed")
	}
	return queryMessages{}.FindListMetadata(context.Background(), convID, []uint64{6})
}
func (queryMessages) FindListMessages(_ context.Context, uid uint64, positions map[uint64]uint64) ([]*msg.MessagePreview, error) {
	if uid != 42 || len(positions) != 1 || positions[9] != 6 {
		return nil, errors.New("body positions changed")
	}
	return []*msg.MessagePreview{{ConvId: 9, MsgSeq: 6, Body: []byte("body")}}, nil
}

type queryRules struct{ repo.MessageUserRuleRepository }

func (queryRules) FindAudience(_ context.Context, id uint64, uid uint64, seqs []uint64) ([]*dto.ListAudience, error) {
	if id != 9 || uid != 42 || len(seqs) != 1 || seqs[0] != 6 {
		return nil, errors.New("audience identity changed")
	}
	return []*dto.ListAudience{{MsgSeq: 6, IsUnreadTarget: 1}}, nil
}

type queryClock struct {
	repo.ConversationSyncClockRepository
}

func (queryClock) Read(context.Context) (*groupdto.ConversationSyncPosition, error) {
	return &groupdto.ConversationSyncPosition{StateId: "state", Revision: 23}, nil
}

type queryChanges struct {
	repo.ConversationSyncChangeRepository
}

func (queryChanges) Page(_ context.Context, uid uint64, after uint64, through uint64, revision uint64, id uint64, owner uint64, limit int) ([]*groupdto.ConversationSyncChange, error) {
	if uid != 42 || after != 3 || through != 23 || revision != 4 || id != 9 || owner != 42 || limit != 500 {
		return nil, errors.New("sync tuple or fixed watermark changed")
	}
	return []*groupdto.ConversationSyncChange{{Uid: 42, ConvId: 10, Revision: 5}}, nil
}
func queryDependencies() testutil.MessageQueryDependencies {
	return testutil.MessageQueryDependencies{State: queryState{}, Heads: queryHeads{}, Counts: queryCounts{}, Deletes: queryDeletes{}, Messages: queryMessages{}, Rules: queryRules{}, Clock: queryClock{}, Changes: queryChanges{}}
}
func TestMessageQueryRPCPreservesBatchIdentityAndMetadata(t *testing.T) {
	client := testutil.NewMessageQueryClient(t, queryDependencies())
	sources, err := client.MessageSources(t.Context(), &pb.MessageSourcesReq{Uid: 42, ConvIds: []uint64{9007199254740993}})
	if err != nil || sources.GetData().GetEpoch() != "epoch" || sources.Data.Heads[0].ConvId != 9007199254740993 || sources.Data.Reads[0].ReadSeq != 50 || len(sources.Data.Pointers) != 1 {
		t.Fatalf("sources: %v %v", sources, err)
	}
	for _, req := range []*pb.MessageMetadataReq{
		{Uid: 42, ConvId: 9, ConvType: 2, Seqs: []uint64{6}},
		{Uid: 42, ConvId: 9, ConvType: 1, Before: 8, Lower: 4, High: 10},
	} {
		response, err := client.MessageMetadata(t.Context(), req)
		if err != nil || response.GetData() == nil || len(response.Data.DeletedSeqs) != 1 || response.Data.DeletedSeqs[0] != 5 || response.Data.Audiences[0].IsUnreadTarget != 1 {
			t.Fatalf("metadata: %v %v", response, err)
		}
	}
	bodies, err := client.MessageBodies(t.Context(), &pb.MessageBodiesReq{Uid: 42, Positions: []*dto.MessagePosition{{ConvId: 9, MsgSeq: 6}}})
	if err != nil || string(bodies.GetData()[0].Body) != "body" {
		t.Fatalf("bodies: %v %v", bodies, err)
	}
}
func TestMessageQueryRPCPreservesHeadAndSyncWatermarks(t *testing.T) {
	client := testutil.NewMessageQueryClient(t, queryDependencies())
	head, err := client.MessageHead(t.Context(), &pb.MessageHeadReq{ConvId: 9})
	if err != nil || head.GetData().GetMsgSeq() != 57 {
		t.Fatalf("head: %v %v", head, err)
	}
	position, err := client.MessageSyncPosition(t.Context(), &pb.MessageSyncPositionReq{})
	if err != nil || position.GetData().GetRevision() != 23 {
		t.Fatalf("position: %v %v", position, err)
	}
	changes, err := client.MessageSyncChanges(t.Context(), &pb.MessageSyncChangesReq{Uid: 42, After: 3, Through: 23, Revision: 4, ConvId: 9, Owner: 42, Limit: 500})
	if err != nil || changes.GetData()[0].ConvId != 10 {
		t.Fatalf("changes: %v %v", changes, err)
	}
	dependencies := queryDependencies()
	dependencies.Heads = queryHeads{err: errors.New("storage failed")}
	failing := testutil.NewMessageQueryClient(t, dependencies)
	if _, err := failing.MessageHead(t.Context(), &pb.MessageHeadReq{ConvId: 9}); status.Code(err) != codes.Internal {
		t.Fatalf("failure returned a zero watermark: %v", err)
	}
}
func TestMessageQueryRPCRejectsUnboundedQueriesBeforeStorage(t *testing.T) {
	client := testutil.NewMessageQueryClient(t, testutil.MessageQueryDependencies{})
	ids := make([]uint64, 501)
	_, err := client.MessageSources(t.Context(), &pb.MessageSourcesReq{Uid: 42, ConvIds: ids})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("unbounded sources: %v", err)
	}
	_, err = client.MessageMetadata(t.Context(), &pb.MessageMetadataReq{Uid: 42, ConvId: 9, ConvType: 2, Seqs: ids})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("unbounded metadata: %v", err)
	}
	_, err = client.MessageSyncChanges(t.Context(), &pb.MessageSyncChangesReq{Uid: 42, Limit: 5002})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("unbounded changes: %v", err)
	}
	_, err = client.MessageBodies(t.Context(), &pb.MessageBodiesReq{})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("missing viewer: %v", err)
	}
	_, err = client.MessageBodies(t.Context(), &pb.MessageBodiesReq{Uid: 42, Positions: []*dto.MessagePosition{{ConvId: 9, MsgSeq: 1}, {ConvId: 9, MsgSeq: 2}}})
	if status.Code(err) != codes.InvalidArgument {
		t.Fatalf("duplicate body positions: %v", err)
	}
}

func TestMessageQueryRegistrationRequiresInternalCredentials(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	rpc := server.NewServer(&config.Config{ServiceSecret: "test-message-query-secret-32-bytes"}, &emptyHistory{}, service.NewMessageQueryService(service.MessageQueryDependencies{}))
	go func() { _ = rpc.Serve(listener) }()
	t.Cleanup(func() { rpc.Stop(); listener.Close() })
	connection, err := grpc.NewClient("passthrough:///auth-test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { connection.Close() })
	_, err = pb.NewMessageQueryServiceClient(connection).MessageHead(t.Context(), &pb.MessageHeadReq{ConvId: 9})
	if status.Code(err) != codes.Unauthenticated {
		t.Fatalf("internal query was reachable without credentials: %v", err)
	}
}

type emptyHistory struct {
	pb.UnimplementedHistoryServiceServer
}

func TestMessageSourceVersionsOmitPreviews(t *testing.T) {
	dependencies := queryDependencies()

	client := testutil.NewMessageQueryClient(t, dependencies)
	response, err := client.MessageSources(t.Context(), &pb.MessageSourcesReq{Uid: 42, ConvIds: []uint64{9}, VersionsOnly: true})
	if err != nil || response.GetData().GetEpoch() != "epoch" || len(response.Data.Heads) != 1 || len(response.Data.Reads) != 1 || len(response.Data.Pointers) != 0 {
		t.Fatalf("compact sources: %v %v", response, err)
	}
}
