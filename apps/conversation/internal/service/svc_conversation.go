package service

import (
	"lark/domain/repo"
	pb "lark/pkg/proto/pb_conversation"
	"lark/pkg/utils"
)

type ConversationService interface{ pb.ConversationServiceServer }
type conversationService struct {
	nowMillis func() int64
	pb.UnimplementedConversationServiceServer
	conversations repo.ConversationRepository
	members       repo.ConversationMemberRepository
	query         QueryDependencies
}

func NewConversationService(conversations repo.ConversationRepository, members repo.ConversationMemberRepository, query QueryDependencies) ConversationService {
	return &conversationService{nowMillis: utils.NowMillis, conversations: conversations, members: members, query: query}
}
