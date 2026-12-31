package service

import (
	"context"
	"math"
	"testing"
	"time"

	"lark/pkg/common/xmysql"
)

func TestSyncPendingPreservesOldestPersonalChange(t *testing.T) {
	s, chat, _ := listIntegrationService(t)
	index := listData(t, s).ChatIndex
	ctx := t.Context()
	if age, ok, err := index.Pending.OldestAge(ctx); err != nil || ok || age != 0 {
		t.Fatalf("empty queue: %v %t %v", age, ok, err)
	}
	// 旧个人变化和整批较新的共享变化。重入同一键不能使旧变化退到队尾。
	if err := chat.Exec(`
		INSERT INTO conversation_sync_pending(uid,conv_id,enqueued_at)
		VALUES(42,9,CURRENT_TIMESTAMP(3)-INTERVAL 1 HOUR);
		INSERT INTO conversation_sync_pending(uid,conv_id)
		WITH RECURSIVE ids(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM ids WHERE n < 500)
		SELECT 0,n FROM ids;
	`).Error; err != nil {
		t.Fatal(err)
	}
	enqueueSyncChange(t, index, 42, 9)
	tx, err := xmysql.BeginTx(ctx, chat)
	if err != nil {
		t.Fatal(err)
	}
	defer xmysql.Rollback(tx)
	if err := index.Pending.EnqueueManyTx(ctx, tx, []uint64{42, 43}, 9); err != nil {
		t.Fatal(err)
	}
	if err := xmysql.Commit(tx); err != nil {
		t.Fatal(err)
	}
	if age, ok, err := index.Pending.OldestAge(ctx); err != nil || !ok || age < time.Hour {
		t.Fatalf("merged pending age: %v %t %v", age, ok, err)
	}
	if n, err := index.Project(ctx); err != nil || n != 500 {
		t.Fatalf("first batch: %d %v", n, err)
	}
	// 时间相同的共享行按会话 ID 排序，第一批最后一个共享位置应为 499。
	var count int64
	if err := chat.Raw(`SELECT COUNT(*) FROM conversation_sync_change WHERE revision=1
		AND ((uid=42 AND conv_id=9) OR (uid=0 AND conv_id BETWEEN 1 AND 499))`).Scan(&count).Error; err != nil || count != 500 {
		t.Fatalf("first batch coverage: %d %v", count, err)
	}
	if n, err := index.Project(ctx); err != nil || n != 2 {
		t.Fatalf("remaining batch: %d %v", n, err)
	}
	// 批量确认时 JSON 键必须保留超过浮点精度范围的完整无符号 ID。
	enqueueSyncChange(t, index, math.MaxUint64, math.MaxUint64-1)
	if n, err := index.Project(ctx); err != nil || n != 1 {
		t.Fatalf("full-width pending key: %d %v", n, err)
	}
	if _, ok, err := index.Pending.OldestAge(ctx); err != nil || ok {
		t.Fatalf("queue did not drain: %t %v", ok, err)
	}
}

func TestSyncPendingSkipsLockedRowsAndPublishesAfterRelease(t *testing.T) {
	s, _, message := listIntegrationService(t)
	index := listData(t, s).MessageIndex
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	enqueueSyncChange(t, index, 0, 1)
	// 锁住一行，另有完整一批可领取。删除时也不能扫描或等待被跳过的键。
	if err := message.Exec(`
		INSERT INTO conversation_sync_pending(uid,conv_id)
		WITH RECURSIVE ids(n) AS (SELECT 2 UNION ALL SELECT n+1 FROM ids WHERE n < 501)
		SELECT 0,n FROM ids`).Error; err != nil {
		t.Fatal(err)
	}
	tx, err := xmysql.BeginTx(ctx, message)
	if err != nil {
		t.Fatal(err)
	}
	defer xmysql.Rollback(tx)
	if err := index.Pending.EnqueueTx(ctx, tx, 0, 1); err != nil {
		t.Fatal(err)
	}
	if n, err := index.Project(ctx); err != nil || n != 500 {
		t.Fatalf("unlocked row blocked: %d %v", n, err)
	}
	if n, err := index.Project(ctx); err != nil || n != 0 {
		t.Fatalf("locked-only queue: %d %v", n, err)
	}
	if err := xmysql.Commit(tx); err != nil {
		t.Fatal(err)
	}
	if n, err := index.Project(ctx); err != nil || n != 1 {
		t.Fatalf("released row: %d %v", n, err)
	}
	rows, err := index.Changes.Page(ctx, 0, 1, 2, 0, 0, 0, 2)
	if err != nil || len(rows) != 1 || rows[0].ConvId != 1 || rows[0].Revision != 2 {
		t.Fatalf("skipped row lost or clock advanced without work: %v %v", rows, err)
	}
}
