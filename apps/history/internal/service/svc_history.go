package service

import (
	"context"
	"errors"

	"go.uber.org/fx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	friend_client "lark/apps/friend/client"
	group_client "lark/apps/group/client"
	"lark/apps/internal/convaccess"
	user_client "lark/apps/user/client"
	"lark/domain/cache"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/messagesync"
	pb "lark/pkg/proto/pb_history"
)

type HistoryService interface{ pb.HistoryServiceServer }
type Dependencies struct {
	fx.In
	State         repo.ServiceStateRepository
	Positions     query.HistoryPositionQuery
	Changes       repo.MessageChangeRepository
	Receipts      repo.MessageRequestReceiptRepository
	Tokens        *messagesync.Tokens
	Messages      repo.MessageRepository
	Friend        friend_client.FriendClient
	Group         group_client.GroupClient
	User          user_client.UserClient
	MessageCache  cache.MessageCache
	HistoryWindow cache.HistoryWindowCache
	Pins          repo.MessagePinRepository
	Readers       repo.MessageReadStateRepository
	Rules         repo.MessageUserRuleRepository
	Deletes       repo.MessageUserDeleteRepository
}
type historyService struct {
	pb.UnimplementedHistoryServiceServer
	dependencies Dependencies
	routing      *convaccess.Router
}

func NewHistoryService(d Dependencies) HistoryService {
	return &historyService{dependencies: d, routing: convaccess.New(d.Friend, d.Group)}
}

const (
	// defaultHistoryPageSize 是历史消息查询未指定条数时的默认页大小。
	defaultHistoryPageSize = 20
	// maxHistoryPageSize 限制历史消息单页返回的消息数。
	maxHistoryPageSize = 100
	// historyPageScanBudget 限制单页筛选可见消息时扫描的候选数。
	historyPageScanBudget = 200
)

func pageLimit(n uint32) uint32 {
	if n == 0 {
		return defaultHistoryPageSize
	}
	return min(n, maxHistoryPageSize)
}

func storageError(operation string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	return status.Errorf(codes.Internal, "%s: %v", operation, err)
}
