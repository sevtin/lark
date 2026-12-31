package cache

import (
	"context"
	"errors"
	"testing"
	"time"

	group "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_conversation"
)

func TestConversationListCacheChecksVersionAndUser(t *testing.T) {
	base, ctx := testSocialCache(t)
	c := NewConversationListCache(base.client)
	key := ConversationProjectionKey{ConvID: 9007199254740993, Version: "v1"}
	item := &pb.ConversationItem{Conversation: &group.ConversationListInfo{ConvId: key.ConvID, ConvName: "original"}, UnreadCount: 3}
	if err := c.WriteBatch(ctx, 42, []ConversationProjectionKey{key}, []*pb.ConversationItem{item}); err != nil {
		t.Fatal(err)
	}
	read := func(uid int64, version string) map[uint64]*pb.ConversationItem {
		t.Helper()
		rows, err := c.ReadBatch(ctx, uid, []ConversationProjectionKey{{ConvID: key.ConvID, Version: version}})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	rows := read(42, "v1")
	if len(rows) != 1 || rows[key.ConvID].Conversation.ConvId != key.ConvID || rows[key.ConvID].UnreadCount != 3 {
		t.Fatalf("lost item/ID precision: %v", rows)
	}
	rows[key.ConvID].Conversation.ConvName = "mutated"
	if read(42, "v1")[key.ConvID].Conversation.ConvName != "original" {
		t.Fatal("cache shares mutable protobuf objects")
	}
	if len(read(43, "v1")) != 0 || len(read(42, "v2")) != 0 {
		t.Fatal("cache accepted another user's item or stale source version")
	}
	// A slow v1 writer can overwrite v2, but cannot make it pass v2 validation.
	if err := c.WriteBatch(ctx, 42, []ConversationProjectionKey{key}, []*pb.ConversationItem{item}); err != nil {
		t.Fatal(err)
	}
	if len(read(42, "v2")) != 0 {
		t.Fatal("stale overwrite accepted")
	}
}

func TestConversationListCoalescingDoesNotCacheAuthorization(t *testing.T) {
	base, ctx := testSocialCache(t)
	c := NewConversationListCache(base.client)
	started, release := make(chan struct{}), make(chan struct{})
	cancelCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, err := c.Coalesce(cancelCtx, 42, []uint64{9}, func(loadCtx context.Context) ([]*pb.ConversationItem, error) {
			close(started)
			<-release
			if err := loadCtx.Err(); err != nil {
				return nil, err
			}
			return []*pb.ConversationItem{{UnreadCount: 3}, nil}, nil
		})
		done <- err
	}()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	// Another caller waits for the already running, uncancelled SQL load.
	go func() { close(release) }()
	items, err := c.Coalesce(ctx, 42, []uint64{9}, func(context.Context) ([]*pb.ConversationItem, error) {
		return []*pb.ConversationItem{{UnreadCount: 3}, nil}, nil
	})
	if err != nil || len(items) != 2 || items[0].UnreadCount != 3 || items[1] != nil {
		t.Fatalf("coalesced result: %v %v", items, err)
	}
	items[0].UnreadCount = 999
	items, err = c.Coalesce(ctx, 42, []uint64{9}, func(context.Context) ([]*pb.ConversationItem, error) {
		return nil, nil // Membership was revoked after the previous request.
	})
	if err != nil || len(items) != 0 {
		t.Fatalf("completed authorization was reused: %v %v", items, err)
	}
}

func TestConversationListHashFieldsExpireIndependentlyAndRejectCorruption(t *testing.T) {
	base, ctx := testSocialCache(t)
	c := NewConversationListCache(base.client).(*conversationListCache)
	first := ConversationProjectionKey{ConvID: 1, Version: "a"}
	second := ConversationProjectionKey{ConvID: 2, Version: "b"}
	item := func(id uint64) *pb.ConversationItem {
		return &pb.ConversationItem{Conversation: &group.ConversationListInfo{ConvId: id}}
	}
	if err := c.WriteBatch(ctx, 42, []ConversationProjectionKey{first}, []*pb.ConversationItem{item(1)}); err != nil {
		t.Fatal(err)
	}
	if err := base.client.Raw().Do(ctx, "HPEXPIRE", c.key(42), 1, "FIELDS", 1, "1").Err(); err != nil {
		t.Fatal(err)
	}
	if err := c.WriteBatch(ctx, 42, []ConversationProjectionKey{second}, []*pb.ConversationItem{item(2)}); err != nil {
		t.Fatal(err)
	}
	// Await Redis' field expiry, rather than deleting the test values ourselves.
	deadline := time.Now().Add(time.Second)
	for {
		values, err := c.ReadBatch(ctx, 42, []ConversationProjectionKey{first, second})
		if err != nil {
			t.Fatal(err)
		}
		if values[1] == nil && values[2] != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("field expiry was extended: %v", values)
		}
		time.Sleep(time.Millisecond)
	}
	if err := base.client.Raw().HSet(ctx, c.key(42), "2", "corrupted protobuf").Err(); err != nil {
		t.Fatal(err)
	}
	if values, err := c.ReadBatch(ctx, 42, []ConversationProjectionKey{second}); err != nil || len(values) != 0 {
		t.Fatalf("corrupt field accepted: %v %v", values, err)
	}
}
