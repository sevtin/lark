package cache

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bytedance/sonic"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/proto"
	group "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_conversation"
	msg "lark/pkg/proto/pb_msg"
)

type conversationListEntry struct {
	Version string               `json:"version"`
	Item    *pb.ConversationItem `json:"item"`
}

func benchmarkConversationItem(id uint64) *pb.ConversationItem {
	return &pb.ConversationItem{
		Conversation: &group.ConversationListInfo{ConvId: id, ConvType: 2, ConvName: "测试群", Avatar: "https://example.test/avatar", MemberCount: 200},
		Settings:     &pb.ListSettings{ConvId: id, Uid: 42, Remark: "备注", StateVer: 7},
		Last: &msg.MessagePreview{
			ConvId: id, MsgSeq: 100, Body: []byte(strings.Repeat("message ", 20)),
			Source: msg.MsgSource_MSG_SOURCE_USER, SenderUid: 42, SenderName: "发送者",
			SenderAvatar: "https://example.test/sender", ChangeSeq: 101,
		},
		UnreadCount: 5,
	}
}

// Isolated Redis fixtures compare identical values and decoding work; these are
// cache microbenchmarks, not authenticated API throughput claims.
func BenchmarkConversationListRead(b *testing.B) {
	base, ctx := testSocialCache(b)
	c := NewConversationListCache(base.client)
	for _, size := range []int{50, 500} {
		keys := make([]ConversationProjectionKey, size)
		items := make([]*pb.ConversationItem, size)
		fields := make([]string, size)
		hashKey := base.client.RealKey(fmt.Sprintf("bench:conversation:%d", size))
		values := make([]any, 0, 2*size)
		stringKeys := make([]string, size)
		pipe := base.client.Raw().Pipeline()
		for i := range size {
			keys[i] = ConversationProjectionKey{ConvID: uint64(i + 1), Version: "version"}
			items[i] = benchmarkConversationItem(uint64(i + 1))
			raw, err := sonic.Marshal(conversationListEntry{Version: "version", Item: items[i]})
			if err != nil {
				b.Fatal(err)
			}
			fields[i] = strconv.Itoa(i + 1)
			stringKeys[i] = hashKey + ":" + fields[i]
			pipe.Set(ctx, stringKeys[i], raw, time.Minute)
			values = append(values, fields[i], raw)
		}
		if _, err := pipe.Exec(ctx); err != nil {
			b.Fatal(err)
		}
		if err := c.WriteBatch(ctx, 42, keys, items); err != nil {
			b.Fatal(err)
		}
		if err := base.client.Raw().HSet(ctx, hashKey, values...).Err(); err != nil {
			b.Fatal(err)
		}
		base.client.Raw().Expire(ctx, hashKey, time.Minute)
		b.Run(fmt.Sprintf("pipeline-json/%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				pipe := base.client.Raw().Pipeline()
				commands := make([]*redis.StringCmd, size)
				for i, key := range stringKeys {
					commands[i] = pipe.Get(ctx, key)
				}
				if _, err := pipe.Exec(ctx); err != nil {
					b.Fatal(err)
				}
				out := make(map[uint64]*pb.ConversationItem, size)
				for i, command := range commands {
					raw, err := command.Bytes()
					var entry conversationListEntry
					if err != nil || sonic.Unmarshal(raw, &entry) != nil || entry.Version != keys[i].Version || entry.Item == nil {
						b.Fatal("invalid pipeline entry")
					}
					out[keys[i].ConvID] = entry.Item
				}
			}
		})
		b.Run(fmt.Sprintf("hash-protobuf/%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if values, err := c.ReadBatch(ctx, 42, keys); err != nil || len(values) != size {
					b.Fatalf("read: %d %v", len(values), err)
				}
			}
		})

		b.Run(fmt.Sprintf("hash-json/%d", size), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				rows, err := base.client.Raw().HMGet(ctx, hashKey, fields...).Result()
				if err != nil {
					b.Fatal(err)
				}
				out := make(map[uint64]*pb.ConversationItem, size)
				for i, value := range rows {
					var entry conversationListEntry
					raw, ok := value.(string)
					if !ok || sonic.UnmarshalString(raw, &entry) != nil || entry.Version != keys[i].Version || entry.Item == nil {
						b.Fatal("invalid cached entry")
					}
					out[keys[i].ConvID] = entry.Item
				}
			}
		})
	}
}

func BenchmarkConversationListEncoding(b *testing.B) {
	item := benchmarkConversationItem(1)
	jsonRaw, _ := sonic.Marshal(item)
	protoRaw, _ := proto.Marshal(item)
	b.Logf("same item: JSON=%d bytes protobuf=%d bytes", len(jsonRaw), len(protoRaw))
	b.Run("json", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			var item pb.ConversationItem
			if err := sonic.Unmarshal(jsonRaw, &item); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("protobuf", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			var item pb.ConversationItem
			if err := proto.Unmarshal(protoRaw, &item); err != nil {
				b.Fatal(err)
			}
		}
	})
}
