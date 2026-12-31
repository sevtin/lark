package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/bytedance/sonic"
	"github.com/redis/go-redis/v9"

	"lark/pkg/common/xredis"
	"lark/pkg/utils"
)

// ErrConversationCursorInvalid reports an absent or unusable pagination checkpoint.
var ErrConversationCursorInvalid = errors.New("conversation cursor is missing or invalid")

func conversationCursorError(err error) error {
	if errors.Is(err, redis.Nil) {
		return ErrConversationCursorInvalid
	}
	return err
}

// ConversationIndexPosition records the generation and high-water mark of one source.
type ConversationIndexPosition struct {
	StateID  string `json:"state_id"`
	Revision uint64 `json:"revision"`
}

// ConversationSyncCursor holds watermarks and keyset positions.
// Baselines and page cursors have distinct Redis namespaces and are isolated by UID.
type ConversationSyncCursor struct {
	Positions map[string]ConversationIndexPosition `json:"positions"`
	Previous  map[string]ConversationIndexPosition `json:"previous,omitempty"`
	Token     string                               `json:"token"`
	Full      bool                                 `json:"full"`
	AfterID   uint64                               `json:"after_id"`
	Source    int                                  `json:"source"`
	Revision  uint64                               `json:"revision"`
	ConvID    uint64                               `json:"conv_id"`
	Owner     uint64                               `json:"owner"`
}

type ConversationSyncCursorCache interface {
	Publish(ctx context.Context, uid int64, state *ConversationSyncCursor, hasMore bool) (baselineToken string, pageToken string, err error)
	Read(ctx context.Context, uid int64, kind string, token string) (*ConversationSyncCursor, error)
}

type conversationSyncCursorCache struct {
	client      *xredis.Client
	nowMillis   func() int64
	tokenRandom io.Reader
}

func NewConversationSyncCursorCache(client *xredis.Client) ConversationSyncCursorCache {
	return &conversationSyncCursorCache{client: client, nowMillis: utils.NowMillis, tokenRandom: rand.Reader}
}
func (c *conversationSyncCursorCache) key(uid int64, kind string, token string) string {
	return c.client.RealKey(fmt.Sprintf("conversation:sync:v3:%d:%s:%s", uid, kind, token))
}

const (
	// conversationSyncRetention 是同步基线和分页检查点的保留时间。
	conversationSyncRetention = 7 * 24 * time.Hour
	// conversationSyncTokenBytes 是同步检查点令牌所用的随机字节数。
	conversationSyncTokenBytes = 24
)

func (c *conversationSyncCursorCache) newToken() (string, error) {
	var bytes [conversationSyncTokenBytes]byte
	if _, err := io.ReadFull(c.tokenRandom, bytes[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes[:]), nil
}

// Publish owns the checkpoint lifecycle: every successful page restores/renews
// its immutable baseline, including the final page. Page state carries enough
// watermarks to recover a missing baseline without changing the round's token.
func (c *conversationSyncCursorCache) Publish(ctx context.Context, uid int64, state *ConversationSyncCursor, hasMore bool) (string, string, error) {
	baselineToken := state.Token
	var err error
	if baselineToken == "" {
		baselineToken, err = c.newToken()
		if err != nil {
			return "", "", err
		}
	}
	baseline, err := sonic.Marshal(&ConversationSyncCursor{Positions: state.Positions})
	if err != nil {
		return "", "", fmt.Errorf("encode conversation sync baseline: %w", err)
	}
	var pageToken string
	var page []byte
	if hasMore {
		pageToken, err = c.newToken()
		if err != nil {
			return "", "", err
		}
		next := *state
		next.Token = baselineToken
		page, err = sonic.Marshal(&next)
		if err != nil {
			return "", "", fmt.Errorf("encode conversation sync page: %w", err)
		}
	}
	// No cursor is returned on partial pipeline failure. Replaying the previous
	// page is safe; its embedded positions can restore the same baseline again.
	expiresAt := utils.TimeFromMillis(c.nowMillis()).Add(conversationSyncRetention)
	_, err = c.client.Raw().Pipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.SetArgs(ctx, c.key(uid, "baseline", baselineToken), baseline, redis.SetArgs{ExpireAt: expiresAt})
		if hasMore {
			pipe.SetArgs(ctx, c.key(uid, "page", pageToken), page, redis.SetArgs{ExpireAt: expiresAt})
		}
		return nil
	})
	if err != nil {
		return "", "", fmt.Errorf("publish conversation sync checkpoint: %w", err)
	}
	return baselineToken, pageToken, nil
}

func (c *conversationSyncCursorCache) Read(ctx context.Context, uid int64, kind string, token string) (*ConversationSyncCursor, error) {
	var command *redis.StringCmd
	switch kind {
	case "baseline":
		// Empty incrementals keep their existing token and refresh it in one round trip.
		command = c.client.Raw().GetEx(ctx, c.key(uid, kind, token), conversationSyncRetention)
	case "page":
		command = c.client.Raw().Get(ctx, c.key(uid, kind, token))
	default:
		return nil, fmt.Errorf("invalid conversation sync cursor kind")
	}
	raw, err := command.Bytes()
	if err != nil {
		return nil, conversationCursorError(err)
	}
	var state ConversationSyncCursor
	if err := sonic.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("decode conversation sync cursor: %w", err)
	}
	return &state, nil
}
