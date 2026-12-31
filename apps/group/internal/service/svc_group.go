package service

import (
	"gorm.io/gorm"

	historyclient "lark/apps/history/client"
	userclient "lark/apps/user/client"
	"lark/domain/cache"
	"lark/domain/query"
	"lark/domain/repo"
	"lark/pkg/eventwire"
	pb "lark/pkg/proto/pb_group"
	"lark/pkg/relationtip"
	"lark/pkg/utils"
)

type GroupService interface{ pb.GroupServiceServer }

type groupService struct {
	events       eventwire.Notifier
	relationTips relationtip.Notifier
	nowMillis    func() int64
	pb.UnimplementedGroupServiceServer
	conversations repo.ConversationRepository
	members       repo.ConversationMemberRepository
	memberSearch  query.GroupMemberSearchQuery
	profiles      repo.UserProfileRepository
	cache         cache.SocialQueryCache
	syncPending   repo.ConversationSyncPendingRepository
	memberBatches repo.GroupMemberBatchRepository
	db            *gorm.DB
	configs       repo.GroupConfigRepository
	notices       repo.GroupNoticeRepository
	requests      repo.GroupRequestRepository
	states        repo.UserListStateRepository
	personal      repo.UserConversationRepository
	history       historyclient.MessageQueryClient
	users         userclient.UserClient
}

func NewGroupService(
	tips *relationtip.Sender,
	events *eventwire.Sender,
	queries cache.SocialQueryCache,
	syncPending repo.ConversationSyncPendingRepository,
	memberBatches repo.GroupMemberBatchRepository,
	db *gorm.DB,
	conversations repo.ConversationRepository,
	members repo.ConversationMemberRepository,
	memberSearch query.GroupMemberSearchQuery,
	profiles repo.UserProfileRepository,
	configs repo.GroupConfigRepository,
	notices repo.GroupNoticeRepository,
	requests repo.GroupRequestRepository,
	states repo.UserListStateRepository,
	personal repo.UserConversationRepository,
	history historyclient.MessageQueryClient,
	users userclient.UserClient,
) *groupService {
	return &groupService{
		relationTips:  tips,
		events:        events,
		nowMillis:     utils.NowMillis,
		cache:         queries,
		syncPending:   syncPending,
		memberBatches: memberBatches,
		db:            db,
		conversations: conversations,
		members:       members,
		memberSearch:  memberSearch,
		profiles:      profiles,
		configs:       configs,
		notices:       notices,
		requests:      requests,
		states:        states,
		personal:      personal,
		history:       history,
		users:         users,
	}
}
