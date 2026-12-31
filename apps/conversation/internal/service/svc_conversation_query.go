package service

import (
	"context"
	"errors"

	"go.uber.org/fx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	historyclient "lark/apps/history/client"
	"lark/domain/cache"
	"lark/domain/repo"
	dto "lark/pkg/proto/dto_group"
)

type ChatSyncPager interface {
	Page(ctx context.Context, uid uint64, after uint64, through uint64, revision uint64, convID uint64, owner uint64, limit int) ([]*dto.ConversationSyncChange, error)
}

type QueryDependencies struct {
	fx.In
	State         repo.ServiceStateRepository
	DB            *gorm.DB
	Clock         repo.ConversationSyncClockRepository
	History       historyclient.MessageQueryClient
	Pending       repo.ConversationSyncPendingRepository
	Projections   cache.ConversationProjectionCache
	Lists         cache.ConversationListCache
	ActivityPages cache.ConversationActivityPageCache
	Users         repo.UserConversationRepository
	SyncCursors   cache.ConversationSyncCursorCache
	ChatChanges   ChatSyncPager
	Activity      *ConversationActivity
}

func queryError(op string, err error) error {
	if code := status.Code(err); code == codes.Canceled || code == codes.DeadlineExceeded {
		return status.Errorf(code, "%s: %v", op, err)
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return status.FromContextError(err).Err()
	}
	return status.Errorf(codes.Internal, "%s: %v", op, err)
}
