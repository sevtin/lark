package service

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/RoaringBitmap/roaring/v2/roaring64"
	"github.com/dgraph-io/ristretto/v2"
	"golang.org/x/sync/singleflight"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/apps/group/client"
	pb "lark/pkg/proto/pb_group"
)

// memberTTL 是中继成员快照的本地缓存有效期。
const memberTTL = time.Hour

// memberRenewWindow 是中继成员快照到期前允许续期的时间窗口。
const memberRenewWindow = 10 * time.Minute

// memberLoadTimeout 是中继恢复成员快照时共享回源的最大耗时。
const memberLoadTimeout = 30 * time.Second

// 快照发布后不可变；增量在副本上应用，分页失败不污染缓存。
type memberSnapshot struct {
	bitmap  *roaring64.Bitmap
	version uint64
}
type Members struct {
	cache     *ristretto.Cache[uint64, *memberSnapshot]
	client    client.GroupClient
	flights   singleflight.Group
	ctx       context.Context
	cancel    context.CancelFunc
	cacheMu   sync.RWMutex
	closeOnce sync.Once
}

func NewMembers(client client.GroupClient) (*Members, error) {
	cache, err := ristretto.NewCache(&ristretto.Config[uint64, *memberSnapshot]{NumCounters: 1e6,
		MaxCost:     256 << 20,
		BufferItems: 64})
	if err != nil {
		return nil, fmt.Errorf("create relay member cache: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Members{cache: cache, client: client, ctx: ctx, cancel: cancel}, nil
}
func (s *Members) Close() {
	s.closeOnce.Do(func() {
		s.cancel()
		// Shared loads stop before their cache is released.
		s.cacheMu.Lock()
		defer s.cacheMu.Unlock()
		s.cache.Close()
	})
}

// Get仅在缓存缺失或消息要求更高版本时回源；旧消息不会降低缓存版本。
func (s *Members) Get(ctx context.Context, convID uint64, minimumVersion uint64) (*memberSnapshot, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s.cacheMu.RLock()
		if err := s.ctx.Err(); err != nil {
			s.cacheMu.RUnlock()
			return nil, err
		}
		current, found := s.cache.Get(convID)
		ttl, validTTL := s.cache.GetTTL(convID)
		s.cacheMu.RUnlock()
		if found && current.version >= minimumVersion && validTTL && ttl >= memberRenewWindow {
			return current, nil
		}
		result := s.flights.DoChan(strconv.FormatUint(convID, 10), func() (any, error) {
			return s.loadShared(ctx, convID, minimumVersion)
		})
		select {
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		case <-ctx.Done():
			return nil, ctx.Err()
		case result := <-result:
			if result.Err != nil {
				return nil, result.Err
			}
			snapshot := result.Val.(*memberSnapshot)
			if snapshot.version >= minimumVersion {
				return snapshot, nil
			}
			// 合并到较低目标版本的并发请求后，重新检查本次消息的版本要求。
		}
	}
}

// Waiters own their cancellation; the bounded shared task belongs to Members.
func (s *Members) loadShared(caller context.Context, convID uint64, minimumVersion uint64) (*memberSnapshot, error) {
	s.cacheMu.RLock()
	defer s.cacheMu.RUnlock()
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(caller), memberLoadTimeout)
	defer cancel()
	stop := context.AfterFunc(s.ctx, cancel)
	defer stop()
	for attempt := 0; attempt < 3; attempt++ {
		snapshot, err := s.load(ctx, convID, minimumVersion)
		if status.Code(err) != codes.Aborted {
			return snapshot, err
		}
	}
	return nil, status.Error(codes.Aborted, "member changes prevented stable pagination")
}

func (s *Members) load(ctx context.Context, convID uint64, minimumVersion uint64) (*memberSnapshot, error) {
	current, found := s.cache.Get(convID)
	if found && current.version >= minimumVersion {
		if ttl, ok := s.cache.GetTTL(convID); ok && ttl < memberRenewWindow {
			s.cache.SetWithTTL(convID, current, int64(current.bitmap.GetSizeInBytes())+64, memberTTL)
			s.cache.Wait()
		}
		return current, nil
	}
	next := &memberSnapshot{}
	req := &pb.ListMembersReq{ConvId: convID}
	if found {
		req.AfterVer = current.version
		req.AfterUid = ^uint64(0)
	}
	for {
		page, err := s.client.ListMembers(ctx, req)
		if err != nil {
			return nil, err
		}
		if page == nil || page.Code != 0 || page.Data == nil {
			return nil, fmt.Errorf("list relay members returned invalid result: %v", page)
		}
		if found && page.Data.MemberVer < current.version {
			return nil, fmt.Errorf("member version regressed")
		}
		if page.Data.MemberVer < minimumVersion {
			return nil, status.Errorf(codes.FailedPrecondition, "member version %d is below message version %d", page.Data.MemberVer, minimumVersion)
		}
		if next.bitmap == nil {
			if found {
				next.bitmap = current.bitmap.Clone()
			} else {
				next.bitmap = roaring64.New()
			}
		}
		next.version = page.Data.MemberVer
		for _, member := range page.Data.Members {
			if member.MemberUid == 0 || member.MemberVer > page.Data.MemberVer {
				return nil, fmt.Errorf("invalid member delta")
			}
			if member.MemberStatus == 0 {
				next.bitmap.Add(member.MemberUid)
			} else {
				next.bitmap.Remove(member.MemberUid)
			}
		}
		if !page.Data.HasMore {
			break
		}
		if len(page.Data.Members) == 0 {
			return nil, fmt.Errorf("member pagination did not advance")
		}
		last := page.Data.Members[len(page.Data.Members)-1]
		if last.MemberVer < req.AfterVer || (last.MemberVer == req.AfterVer && last.MemberUid <= req.AfterUid) {
			return nil, fmt.Errorf("member cursor did not advance")
		}
		req.AfterVer = last.MemberVer
		req.AfterUid = last.MemberUid
		req.ExpectedVer = protoVersion(next.version)
	}
	s.cache.SetWithTTL(convID, next, int64(next.bitmap.GetSizeInBytes())+64, memberTTL)
	s.cache.Wait()
	// 准入拒绝仍可使用本次完整结果，不能确认消息但丢弃广播。
	return next, nil
}
func protoVersion(version uint64) *uint64 { return &version }
