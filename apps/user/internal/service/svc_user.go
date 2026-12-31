package service

import (
	"crypto/subtle"

	"gorm.io/gorm"

	"lark/apps/user/internal/config"
	"lark/domain/cache"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xjwt"
	"lark/pkg/common/xsnowflake"
	pb "lark/pkg/proto/pb_user"
	"lark/pkg/utils"
)

type UserService interface{ pb.UserServiceServer }

type AccessTokenIssuer interface {
	RefreshExpiry() int64
	Sign(uid int64, sessionID int64, version uint64) (token string, expiresAt int64, err error)
}

type WebSocketTokenIssuer interface {
	Issue(uid int64, platform uint32) (*pb.WsToken, error)
}

type userService struct {
	pb.UnimplementedUserServiceServer
	db                  *gorm.DB
	cfg                 *config.Config
	accountRepo         repo.UserAccountRepository
	profileRepo         repo.UserProfileRepository
	configRepo          repo.UserConfigRepository
	friends             repo.FriendRepository
	blocks              repo.UserBlockRepository
	sessionRepo         repo.UserSessionRepository
	walletRepo          repo.WalletRepository
	walletSecurityRepo  repo.WalletSecurityRepository
	queries             cache.SocialQueryCache
	codeCache           cache.UserCodeCache
	sessionCache        cache.UserSessionCache
	sender              CodeSender
	tokens              AccessTokenIssuer
	wsTokens            WebSocketTokenIssuer
	nowMillis           func() int64
	newRefreshToken     func() (string, error)
	newVerificationCode func() (string, error)
}

func NewUserService(
	cfg *config.Config,
	db *gorm.DB,
	accountRepo repo.UserAccountRepository,
	profileRepo repo.UserProfileRepository,
	configRepo repo.UserConfigRepository,
	friends repo.FriendRepository,
	blocks repo.UserBlockRepository,
	sessionRepo repo.UserSessionRepository,
	walletRepo repo.WalletRepository,
	walletSecurityRepo repo.WalletSecurityRepository,
	queries cache.SocialQueryCache,
	codeCache cache.UserCodeCache,
	sessionCache cache.UserSessionCache,
	sender CodeSender,
	tokens AccessTokenIssuer,
	wsTokens WebSocketTokenIssuer,
) UserService {
	return &userService{
		db:                  db,
		cfg:                 cfg,
		accountRepo:         accountRepo,
		profileRepo:         profileRepo,
		configRepo:          configRepo,
		friends:             friends,
		blocks:              blocks,
		sessionRepo:         sessionRepo,
		walletRepo:          walletRepo,
		walletSecurityRepo:  walletSecurityRepo,
		queries:             queries,
		codeCache:           codeCache,
		sessionCache:        sessionCache,
		sender:              sender,
		tokens:              tokens,
		wsTokens:            wsTokens,
		nowMillis:           utils.NowMillis,
		newRefreshToken:     xjwt.RandomToken,
		newVerificationCode: xjwt.Code,
	}
}

// Passwords arrive as the client-computed lowercase MD5; never hash the digest again.
func passwordMatch(stored string, digest string) bool {
	return len(stored) == 32 && len(digest) == 32 && subtle.ConstantTimeCompare([]byte(stored), []byte(digest)) == 1
}

func (s *userService) newSession(uid int64, device string, platform uint32, name, version, ip string) *po.UserSession {
	now := s.nowMillis()
	return &po.UserSession{
		SessionID:  xsnowflake.NewSnowflakeID(),
		UID:        uid,
		DeviceID:   device,
		Platform:   platform,
		DeviceName: name,
		AppVer:     version,
		LoginIP:    ip,
		TokenVer:   1,
		LoginTs:    now,
		ActiveTs:   now,
		CreatedTs:  now,
		UpdatedTs:  now,
	}
}

func (s *userService) issue(session *po.UserSession) (*pb.TokenData, error) {
	refresh, err := s.newRefreshToken()
	if err != nil {
		return nil, err
	}
	hash := xjwt.Hash(refresh)
	session.RefreshTokenHash = &hash
	session.ExpiresTs = s.tokens.RefreshExpiry()
	access, exp, err := s.tokens.Sign(session.UID, session.SessionID, session.TokenVer)
	if err != nil {
		return nil, err
	}
	return &pb.TokenData{
		AccessToken:      access,
		RefreshToken:     refresh,
		AccessExpiresTs:  exp,
		RefreshExpiresTs: session.ExpiresTs,
		Uid:              session.UID,
		SessionId:        session.SessionID,
	}, nil
}
