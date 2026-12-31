package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/RoaringBitmap/roaring/v2/roaring64"
	"google.golang.org/grpc"
	dto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_group"
)

type memberClient struct {
	pb.GroupServiceClient
	list func(context.Context, *pb.ListMembersReq) (*pb.ListMembersResp, error)
}

func (c *memberClient) ListMembers(ctx context.Context, req *pb.ListMembersReq, _ ...grpc.CallOption) (*pb.ListMembersResp, error) {
	return c.list(ctx, req)
}
func TestLargeGroupDeltaAndRenewal(t *testing.T) {
	// size 是成员缓存分页测试用来跨越分页边界的成员总数。
	const size = 300001
	version := uint64(1)
	calls := 0
	client := &memberClient{list: func(_ context.Context, req *pb.ListMembersReq) (*pb.ListMembersResp, error) {
		calls++
		page := &pb.ListMembersResp{Data: &pb.ListMembersData{MemberVer: version}}
		if version == 1 && req.AfterVer < 1 {
			start := req.AfterUid + 1
			if req.AfterVer == 0 {
				start = 1
			}
			// Baseline members share version 1; continuation remains within that version.
			end := min(start+9999, uint64(size))
			for uid := start; uid <= end; uid++ {
				page.Data.Members = append(page.Data.Members, &dto.MemberChange{MemberUid: uid, MemberVer: 1})
			}
			page.Data.HasMore = end < size
		} else if version == 1 && req.AfterVer == 1 && req.AfterUid < uint64(size) {
			start := req.AfterUid + 1
			end := min(start+9999, uint64(size))
			for uid := start; uid <= end; uid++ {
				page.Data.Members = append(page.Data.Members, &dto.MemberChange{MemberUid: uid, MemberVer: 1})
			}
			page.Data.HasMore = end < size
		} else if version == 2 && req.AfterVer == 1 {
			page.Data.Members = []*dto.MemberChange{{MemberUid: 7, MemberVer: 2, MemberStatus: 2}, {MemberUid: size + 1, MemberVer: 2}}
		}
		return page, nil
	}}
	members, err := NewMembers(client)
	if err != nil {
		t.Fatal(err)
	}
	defer members.Close()
	first, err := members.Get(context.Background(), 9, version)
	if err != nil {
		t.Fatal(err)
	}
	if first.bitmap.GetCardinality() != size || calls != 31 {
		t.Fatalf("size=%d calls=%d", first.bitmap.GetCardinality(), calls)
	}
	version = 2
	second, err := members.Get(context.Background(), 9, version)
	if err != nil {
		t.Fatal(err)
	}
	if second.version != 2 || second.bitmap.Contains(7) || !second.bitmap.Contains(size+1) || !first.bitmap.Contains(7) {
		t.Fatal("delta corrupted snapshot or did not apply")
	}
	members.cache.SetWithTTL(9, second, 1000, 9*time.Minute)
	members.cache.Wait()
	if _, err := members.Get(context.Background(), 9, version); err != nil {
		t.Fatal(err)
	}
	ttl, ok := members.cache.GetTTL(9)
	if !ok || ttl < 59*time.Minute {
		t.Fatalf("TTL not renewed: %s", ttl)
	}
}
func TestFailedPageDoesNotPublishPartialCache(t *testing.T) {
	client := &memberClient{list: func(_ context.Context, req *pb.ListMembersReq) (*pb.ListMembersResp, error) {
		if req.AfterUid == 1 {
			return nil, errors.New("RPC unavailable")
		}
		return &pb.ListMembersResp{Data: &pb.ListMembersData{MemberVer: 2, Members: []*dto.MemberChange{{MemberUid: 1, MemberVer: 2}}, HasMore: true}}, nil
	}}
	members, err := NewMembers(client)
	if err != nil {
		t.Fatal(err)
	}
	defer members.Close()
	original := &memberSnapshot{bitmap: roaring64.BitmapOf(9), version: 1}
	members.cache.SetWithTTL(8, original, 1000, time.Hour)
	members.cache.Wait()
	if _, err := members.Get(context.Background(), 8, 2); err == nil {
		t.Fatal("expected page failure")
	}
	cached, _ := members.cache.Get(8)
	if cached != original || cached.bitmap.Contains(1) {
		t.Fatal("partial delta published")
	}
}
func TestConcurrentMissesShareRPC(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	client := &memberClient{list: func(_ context.Context, _ *pb.ListMembersReq) (*pb.ListMembersResp, error) {
		once.Do(func() { close(started) })
		<-release
		return &pb.ListMembersResp{Data: &pb.ListMembersData{MemberVer: 1}}, nil
	}}
	members, err := NewMembers(client)
	if err != nil {
		t.Fatal(err)
	}
	defer members.Close()
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Go(func() {
			if _, err := members.Get(context.Background(), 1, 1); err != nil {
				t.Error(err)
			}
		})
	}
	<-started
	close(release)
	wg.Wait()
}

func TestCachedMemberVersionAvoidsRPC(t *testing.T) {
	client := &memberClient{list: func(context.Context, *pb.ListMembersReq) (*pb.ListMembersResp, error) {
		t.Error("matching or older message version triggered RPC")
		return nil, errors.New("unexpected RPC")
	}}
	members, err := NewMembers(client)
	if err != nil {
		t.Fatal(err)
	}
	defer members.Close()
	current := &memberSnapshot{bitmap: roaring64.BitmapOf(10, 20), version: 7}
	members.cache.SetWithTTL(9, current, 1000, time.Hour)
	members.cache.Wait()
	for _, version := range []uint64{7, 6, 0} {
		snapshot, err := members.Get(context.Background(), 9, version)
		if err != nil || snapshot != current {
			t.Fatalf("version %d: snapshot=%v error=%v", version, snapshot, err)
		}
	}
	// Near expiry renewal must also avoid RPC and retain the snapshot/version.
	members.cache.SetWithTTL(9, current, 1000, 9*time.Minute)
	members.cache.Wait()
	if _, err := members.Get(context.Background(), 9, 7); err != nil {
		t.Fatal(err)
	}
	ttl, ok := members.cache.GetTTL(9)
	if !ok || ttl < 59*time.Minute {
		t.Fatalf("cache not renewed: %s", ttl)
	}
}

func TestMemberResponseBelowMessageVersionIsRejected(t *testing.T) {
	client := &memberClient{list: func(context.Context, *pb.ListMembersReq) (*pb.ListMembersResp, error) {
		return &pb.ListMembersResp{Data: &pb.ListMembersData{MemberVer: 2, Members: []*dto.MemberChange{{MemberUid: 10, MemberVer: 2}}}}, nil
	}}
	members, err := NewMembers(client)
	if err != nil {
		t.Fatal(err)
	}
	defer members.Close()
	if _, err := members.Get(context.Background(), 9, 3); err == nil {
		t.Fatal("accepted snapshot older than message")
	}
	if _, found := members.cache.Get(9); found {
		t.Fatal("published insufficient snapshot")
	}
}

func TestConcurrentMessagesRecheckHigherVersion(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	calls := 0
	client := &memberClient{list: func(_ context.Context, req *pb.ListMembersReq) (*pb.ListMembersResp, error) {
		calls++
		if calls == 1 {
			close(started)
			<-release
			return &pb.ListMembersResp{Data: &pb.ListMembersData{MemberVer: 1, Members: []*dto.MemberChange{{MemberUid: 10, MemberVer: 1}}}}, nil
		}
		if req.AfterVer != 1 {
			return nil, errors.New("higher message did not increment from cached version")
		}
		return &pb.ListMembersResp{Data: &pb.ListMembersData{MemberVer: 2, Members: []*dto.MemberChange{{MemberUid: 10, MemberVer: 2, MemberStatus: 2}}}}, nil
	}}
	members, err := NewMembers(client)
	if err != nil {
		t.Fatal(err)
	}
	defer members.Close()
	lowDone := make(chan error, 1)
	go func() { _, err := members.Get(context.Background(), 9, 1); lowDone <- err }()
	<-started
	highDone := make(chan error, 1)
	go func() {
		snapshot, err := members.Get(context.Background(), 9, 2)
		if err == nil && (snapshot.version != 2 || snapshot.bitmap.Contains(10)) {
			err = errors.New("higher message used stale recipients")
		}
		highDone <- err
	}()
	close(release)
	if err := <-lowDone; err != nil {
		t.Fatal(err)
	}
	if err := <-highDone; err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("RPC calls=%d want 2", calls)
	}
}

type observedWaitContext struct {
	context.Context
	entered chan struct{}
	once    sync.Once
}

func (c *observedWaitContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestMemberLoadSurvivesFirstWaiterCancellation(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	client := &memberClient{list: func(ctx context.Context, _ *pb.ListMembersReq) (*pb.ListMembersResp, error) {
		once.Do(func() { close(started) })
		<-release
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return &pb.ListMembersResp{Data: &pb.ListMembersData{MemberVer: 1}}, nil
	}}
	members, err := NewMembers(client)
	if err != nil {
		t.Fatal(err)
	}
	defer members.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan error, 1)
	go func() { _, err := members.Get(ctx, 9, 1); first <- err }()
	<-started
	waiting := &observedWaitContext{Context: context.Background(), entered: make(chan struct{})}
	second := make(chan error, 1)
	go func() { _, err := members.Get(waiting, 9, 1); second <- err }()
	<-waiting.entered
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("first waiter: %v", err)
	}
	close(release)
	if err := <-second; err != nil {
		t.Fatalf("first waiter canceled shared load: %v", err)
	}
}

func TestMembersCloseCancelsInflightLoad(t *testing.T) {
	started := make(chan struct{})
	client := &memberClient{list: func(ctx context.Context, _ *pb.ListMembersReq) (*pb.ListMembersResp, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	members, err := NewMembers(client)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { _, err := members.Get(context.Background(), 9, 1); result <- err }()
	<-started
	closed := make(chan struct{})
	go func() { members.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("Close did not stop the shared member request")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Get during Close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Get did not stop on Close")
	}
	if _, err := members.Get(context.Background(), 9, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("Get after Close: %v", err)
	}
	members.Close()
}
