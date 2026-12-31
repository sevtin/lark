package cache

import (
	"errors"
	"testing"
	"time"
)

func TestConversationSyncCursorsAreCompactAndSurviveShortInterruptions(t *testing.T) {
	base, ctx := testSocialCache(t)
	c := NewConversationSyncCursorCache(base.client)
	state := &ConversationSyncCursor{Full: true, AfterID: 9007199254740993, Positions: map[string]ConversationIndexPosition{"chat": {StateID: "epoch", Revision: 19}}}
	baseline, token, err := c.Publish(ctx, 42, state, true)
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Read(ctx, 42, "page", token)
	if err != nil || got.AfterID != state.AfterID || got.Token != baseline {
		t.Fatalf("round trip: %v %v", got, err)
	}
	for _, identity := range []struct {
		uid  int64
		kind string
	}{{43, "page"}, {42, "baseline"}} {
		if _, err := c.Read(ctx, identity.uid, identity.kind, token); !errors.Is(err, ErrConversationCursorInvalid) {
			t.Fatalf("cursor isolation: %v", err)
		}
	}
	ttl := base.client.Raw().TTL(ctx, c.(*conversationSyncCursorCache).key(42, "page", token)).Val()
	if ttl < 6*24*time.Hour {
		t.Fatalf("resume cursor TTL too short: %s", ttl)
	}
}

func TestConversationSyncPublishRestoresItsBaselineAndRenewsRetention(t *testing.T) {
	base, ctx := testSocialCache(t)
	c := NewConversationSyncCursorCache(base.client)
	raw := c.(*conversationSyncCursorCache)
	state := &ConversationSyncCursor{Positions: map[string]ConversationIndexPosition{"chat": {StateID: "chat", Revision: 9}, "message": {StateID: "message", Revision: 17}}, Full: true, AfterID: 50}
	baseline, page, err := c.Publish(ctx, 42, state, true)
	if err != nil {
		t.Fatal(err)
	}
	if state.Token != "" {
		t.Fatal("publisher mutated its caller's cursor")
	}
	if err := base.client.Raw().Del(ctx, raw.key(42, "baseline", baseline)).Err(); err != nil {
		t.Fatal(err)
	}
	saved, err := c.Read(ctx, 42, "page", page)
	if err != nil || saved.Token != baseline {
		t.Fatalf("page lost with baseline: %v %v", saved, err)
	}
	restored, next, err := c.Publish(ctx, 42, saved, false)
	if err != nil || restored != baseline || next != "" {
		t.Fatalf("completion changed the round's token: %q %q %v", restored, next, err)
	}
	got, err := c.Read(ctx, 42, "baseline", baseline)
	if err != nil || got.Positions["message"].Revision != 17 || got.Positions["chat"].Revision != 9 {
		t.Fatalf("restored incorrect watermarks: %v %v", got, err)
	}
	if err := base.client.Raw().Expire(ctx, raw.key(42, "baseline", baseline), time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(ctx, 42, "baseline", baseline); err != nil {
		t.Fatal(err)
	}
	if ttl := base.client.Raw().TTL(ctx, raw.key(42, "baseline", baseline)).Val(); ttl < 6*24*time.Hour {
		t.Fatalf("active baseline did not renew: %v", ttl)
	}
}

func TestConversationSyncPublishFailureReturnsNoCheckpoint(t *testing.T) {
	base, ctx := testSocialCache(t)
	c := NewConversationSyncCursorCache(base.client)
	if err := base.client.Close(); err != nil {
		t.Fatal(err)
	}
	baseline, page, err := c.Publish(ctx, 42, &ConversationSyncCursor{}, true)
	if err == nil || baseline != "" || page != "" {
		t.Fatalf("failed publisher returned a checkpoint: %q %q %v", baseline, page, err)
	}
}
