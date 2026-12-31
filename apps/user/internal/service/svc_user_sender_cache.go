package service

import (
	"context"
	"strconv"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/apps/internal/socialcache"
	"lark/domain/cache"
)

func (s *userService) invalidateSender(ctx context.Context, uid int64) (string, error) {
	ticket, err := s.queries.InvalidateField(ctx, cache.SenderDisplayScope, strconv.FormatInt(uid, 10))
	if err != nil {
		return "", status.Errorf(codes.Unavailable, "invalidate sender display: %v", err)
	}
	return ticket, nil
}

func (s *userService) scheduleSenderDelete(ticket string) {
	socialcache.ScheduleDelete(s.queries, cache.SenderDisplayScope, ticket)
}
