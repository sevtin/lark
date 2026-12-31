package service

import (
	userclient "lark/apps/user/client"
	"lark/domain/cache"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/eventwire"
	pb "lark/pkg/proto/pb_friend"
	"lark/pkg/relationtip"

	"gorm.io/gorm"

	"lark/pkg/utils"
)

type FriendService interface{ pb.FriendServiceServer }

type friendService struct {
	events       eventwire.Notifier
	relationTips relationtip.Notifier
	nowMillis    func() int64
	pb.UnimplementedFriendServiceServer
	privateAccess query.PrivateAccessQuery
	conversations repo.ConversationRepository
	members       repo.ConversationMemberRepository
	cache         cache.SocialQueryCache
	syncPending   repo.ConversationSyncPendingRepository
	db            *gorm.DB
	profiles      repo.UserProfileRepository
	accounts      repo.UserAccountRepository
	friends       repo.FriendRepository
	blocks        repo.UserBlockRepository
	requests      repo.FriendRequestRepository
	states        repo.UserListStateRepository
	personal      repo.UserConversationRepository
	users         userclient.UserClient
}

func NewFriendService(
	tips *relationtip.Sender,
	events *eventwire.Sender,
	queries cache.SocialQueryCache,
	syncPending repo.ConversationSyncPendingRepository,
	db *gorm.DB,
	privateAccess query.PrivateAccessQuery,
	conversations repo.ConversationRepository,
	members repo.ConversationMemberRepository,
	friends repo.FriendRepository,
	profiles repo.UserProfileRepository,
	accounts repo.UserAccountRepository,
	blocks repo.UserBlockRepository,
	requests repo.FriendRequestRepository,
	states repo.UserListStateRepository,
	personal repo.UserConversationRepository,
	users userclient.UserClient,
) FriendService {
	return &friendService{
		relationTips:  tips,
		events:        events,
		nowMillis:     utils.NowMillis,
		cache:         queries,
		syncPending:   syncPending,
		db:            db,
		privateAccess: privateAccess,
		conversations: conversations,
		members:       members,
		friends:       friends,
		profiles:      profiles,
		accounts:      accounts,
		blocks:        blocks,
		requests:      requests,
		states:        states,
		personal:      personal,
		users:         users,
	}
}
