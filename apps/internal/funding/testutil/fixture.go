// Package testutil只在显式提供测试依赖时创建随机隔离库，不触碰chat/message。
package testutil

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	driver "github.com/go-sql-driver/mysql"
	"google.golang.org/grpc"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	friendclient "lark/apps/friend/client"
	groupclient "lark/apps/group/client"
	historyclient "lark/apps/history/client"
	"lark/apps/internal/funding"
	userclient "lark/apps/user/client"
	"lark/domain/cache"
	"lark/domain/po"
	"lark/domain/repo"
	"lark/pkg/common/xmysql"
	"lark/pkg/common/xredis"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/conf"
	"lark/pkg/paysecurity"
	groupdto "lark/pkg/proto/dto_group"
	access "lark/pkg/proto/dto_msg"
	dtoUser "lark/pkg/proto/dto_user"
	friend "lark/pkg/proto/pb_friend"
	group "lark/pkg/proto/pb_group"
	history "lark/pkg/proto/pb_history"
	user "lark/pkg/proto/pb_user"
	"lark/pkg/walletledger"
)

var snowflakeOnce sync.Once

type Fixture struct {
	Groups    groupclient.GroupClient
	DB        *gorm.DB
	Redis     *xredis.Client
	Wallets   repo.WalletRepository
	Security  repo.WalletSecurityRepository
	Flows     repo.WalletFlowRepository
	Outbox    repo.WalletOutboxRepository
	Ledger    *walletledger.Ledger
	Passwords *paysecurity.Verifier
	Auth      *funding.Authorizer
	Recorder  *funding.Recorder
	Expiry    cache.FundingExpiry
}

func New(t *testing.T, schemas ...string) *Fixture {
	t.Helper()
	dsn := os.Getenv("SWALLOW_FUNDING_TEST_MYSQL")
	address := os.Getenv("SWALLOW_FUNDING_TEST_REDIS")
	if dsn == "" || address == "" {
		t.Skip("set SWALLOW_FUNDING_TEST_MYSQL and SWALLOW_FUNDING_TEST_REDIS for isolated integration")
	}
	cfg, err := driver.ParseDSN(dsn)
	if err != nil {
		t.Fatal("invalid test DSN")
	}
	cfg.MultiStatements = true
	cfg.ParseTime = true
	cfg.DBName = ""
	admin, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	name := "funding_test_" + hex.EncodeToString(b[:])
	if err := admin.Exec("CREATE DATABASE `" + name + "`").Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec("DROP DATABASE `" + name + "`"); db, _ := admin.DB(); db.Close() })
	cfg.DBName = name
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(24)
	t.Cleanup(func() { sqlDB.Close() })
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Join(filepath.Dir(file), "../../../..")
	for _, schema := range append([]string{"schema_wallet.sql"}, schemas...) {
		raw, err := os.ReadFile(filepath.Join(root, "scripts/mysql", schema))
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		for _, database := range []string{"chat", "message"} {
			text = strings.ReplaceAll(text, "CREATE DATABASE IF NOT EXISTS `"+database+"`", "CREATE DATABASE IF NOT EXISTS `"+name+"`")
			text = strings.ReplaceAll(text, "USE `"+database+"`;", "USE `"+name+"`;")
		}
		if err := db.Exec(text).Error; err != nil {
			t.Fatalf("load %s: %v", schema, err)
		}
	}
	redis, err := xredis.NewClient(t.Context(), &conf.Redis{Address: []string{address}, Single: true, Prefix: name + ":"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx := context.Background()
		keys, _ := redis.Raw().Keys(ctx, name+":*").Result()
		if len(keys) > 0 {
			redis.Raw().Del(ctx, keys...)
		}
		redis.Close()
	})
	snowflakeOnce.Do(func() {
		if err := xsnowflake.NewSnowflake(25); err != nil {
			t.Fatal(err)
		}
	})
	w := repo.NewWalletRepository(db)
	f := repo.NewWalletFlowRepository(db)
	security := repo.NewWalletSecurityRepository(db)
	outbox := repo.NewWalletOutboxRepository(db)
	return &Fixture{Groups: groups{}, DB: db, Redis: redis, Wallets: w, Security: security, Flows: f, Outbox: outbox, Ledger: walletledger.New(w, f), Passwords: paysecurity.New(security, cache.NewPaymentGuard(redis)), Auth: funding.NewAuthorizer(friends{}, users{}, historyReader{}, groups{}), Recorder: funding.NewRecorder(outbox), Expiry: cache.NewFundingExpiry(redis)}
}
func (f *Fixture) SeedWallet(t *testing.T, uid uint64, balance uint64, password string) {
	t.Helper()
	hash := ""
	var err error
	if password != "" {
		hash, err = paysecurity.Hash(password)
		if err != nil {
			t.Fatal(err)
		}
	}
	tx, err := xmysql.BeginTx(t.Context(), f.DB)
	if err != nil {
		t.Fatal(err)
	}
	defer xmysql.Rollback(tx)
	if err := f.Wallets.CreateTx(t.Context(), tx, &po.Wallet{WalletID: uid, UID: uid, AssetType: 1, Currency: "CNY", Status: 1, Balance: balance}); err != nil {
		t.Fatal(err)
	}
	if err := f.Security.CreateTx(t.Context(), tx, &po.WalletSecurity{UID: uid, PayPasswordHash: hash}); err != nil {
		t.Fatal(err)
	}
	if err := xmysql.Commit(tx); err != nil {
		t.Fatal(err)
	}
}
func (f *Fixture) Balance(t *testing.T, uid uint64) uint64 {
	t.Helper()
	row, err := f.Wallets.ByOwner(t.Context(), uid, "CNY")
	if err != nil {
		t.Fatal(err)
	}
	return row.Balance
}
func (f *Fixture) Count(t *testing.T, table string) int64 {
	t.Helper()
	var n int64
	if err := f.DB.Table(table).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}
func UUID(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

type friends struct{ friendclient.FriendClient }

func (friends) Access(_ context.Context, req *friend.AccessReq, _ ...grpc.CallOption) (*friend.AccessResp, error) {
	return &friend.AccessResp{Data: &access.Access{ConvId: req.ConvId, ConvType: 1, MemberUid: uint64(req.Uid), MemberVer: 1, PrivateUidLow: 10, PrivateUidHigh: 20}}, nil
}

type users struct{ userclient.UserClient }

func (users) SenderDisplay(context.Context, *user.SenderDisplayReq, ...grpc.CallOption) (*user.SenderDisplayResp, error) {
	return &user.SenderDisplayResp{Data: &dtoUser.UserDisplay{Nickname: "sender"}}, nil
}

type historyReader struct {
	historyclient.MessageQueryClient
}

func (historyReader) MessageSources(context.Context, *history.MessageSourcesReq, ...grpc.CallOption) (*history.MessageSourcesResp, error) {
	return &history.MessageSourcesResp{Data: &history.MessageSourcesData{Epoch: "funding-test"}}, nil
}

type groups struct{ groupclient.GroupClient }

func (groups) Access(_ context.Context, req *group.AccessReq, _ ...grpc.CallOption) (*group.AccessResp, error) {
	if req.Uid != 10 && req.Uid != 20 && req.Uid != 30 {
		return &group.AccessResp{Code: 1}, nil
	}
	return &group.AccessResp{Data: &access.Access{ConvId: req.ConvId, ConvType: 2, MemberUid: uint64(req.Uid), MemberVer: 2, JoinVer: 1}}, nil
}
func (groups) ValidateMembers(_ context.Context, req *group.ValidateMembersReq, _ ...grpc.CallOption) (*group.ValidateMembersResp, error) {
	var members []*access.Member
	for _, uid := range req.MemberUids {
		if uid == 10 || uid == 20 || uid == 30 {
			members = append(members, &access.Member{MemberUid: uid})
		}
	}
	return &group.ValidateMembersResp{Data: members}, nil
}

func (groups) MemberDisplays(_ context.Context, req *group.MemberDisplaysReq, _ ...grpc.CallOption) (*group.MemberDisplaysResp, error) {
	data := make([]*groupdto.MemberSearchItem, 0, len(req.MemberUids))
	for _, uid := range req.MemberUids {
		data = append(data, &groupdto.MemberSearchItem{MemberUid: uid, Alias: fmt.Sprintf("群成员%d", uid), Nickname: "公开昵称", AvatarSmall: "avatar.png"})
	}
	return &group.MemberDisplaysResp{Data: data}, nil
}
