package service

import (
	"go.uber.org/fx"

	"lark/domain/query"
	"lark/domain/repo"
	pb "lark/pkg/proto/pb_history"
)

// MessageQueryService owns message read models. Its methods never call group or
// conversation; trusted callers supply the identity and enforce membership.
type MessageQueryService struct {
	pb.UnimplementedMessageQueryServiceServer
	dependencies MessageQueryDependencies
}
type MessageQueryDependencies struct {
	fx.In
	Counts   query.MessageCountQuery
	Previews query.MessagePreviewQuery
	State    repo.ServiceStateRepository
	Heads    repo.MessageCommitHeadRepository
	Messages repo.MessageRepository
	Rules    repo.MessageUserRuleRepository
	Deletes  repo.MessageUserDeleteRepository
	Clock    repo.ConversationSyncClockRepository
	Changes  repo.ConversationSyncChangeRepository
}

func NewMessageQueryService(dependencies MessageQueryDependencies) *MessageQueryService {
	return &MessageQueryService{dependencies: dependencies}
}
