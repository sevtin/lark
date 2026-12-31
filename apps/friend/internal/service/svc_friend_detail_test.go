package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"gorm.io/gorm"

	"lark/domain/repo"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_friend"
	user "lark/pkg/proto/dto_user"
	pb "lark/pkg/proto/pb_friend"
)

type detailFriendAccess struct {
	repo.FriendRepository
	err error
}

func (r detailFriendAccess) ProfileAccess(_ context.Context, uid uint64, target uint64) (*dto.FriendDetail, error) {
	if uid != 10 || target != 20 {
		return nil, gorm.ErrRecordNotFound
	}
	if r.err != nil {
		return nil, r.err
	}
	return &dto.FriendDetail{FriendUid: target, ConvId: 9, Remark: "本人备注"}, nil
}

type friendPublicProfiles struct{ repo.UserProfileRepository }

func (friendPublicProfiles) GetPublic(_ context.Context, uid int64) (*user.PublicProfile, error) {
	return &user.PublicProfile{Uid: uid, Nickname: "好友昵称", Bio: "公开签名", AvatarSmall: "avatar.png"}, nil
}

type friendPublicAccounts struct{ repo.UserAccountRepository }

func (friendPublicAccounts) Identity(context.Context, int64) (*user.UserAccountIdentity, error) {
	return &user.UserAccountIdentity{AccountId: "friend020"}, nil
}

func (r accessBlocks) Get(_ context.Context, uid uint64, target uint64) (*dto.UserBlock, error) {
	if r.err != nil {
		return nil, r.err
	}
	if uid == r.blocker && target == r.blocked {
		return &dto.UserBlock{}, nil
	}
	return nil, gorm.ErrRecordNotFound
}

func TestDetailRequiresCurrentOwnedFriendAndAllowsOwnBlacklist(t *testing.T) {
	s := &friendService{
		friends: detailFriendAccess{}, profiles: friendPublicProfiles{}, accounts: friendPublicAccounts{},
		blocks: accessBlocks{blocker: 10, blocked: 20},
	}
	resp, err := s.Detail(t.Context(), &pb.DetailReq{Uid: 10, TargetUid: 20})
	if err != nil || resp.Code != 0 || !resp.Data.Blocked || resp.Data.BlockedBy || resp.Data.Profile.AccountId != "friend020" || resp.Data.Remark != "本人备注" {
		t.Fatalf("blocked friend's detail unavailable: %v %v", resp, err)
	}
	encoded, err := sonic.Marshal(resp.Data)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"phone", "country_code", "first_name", "last_name", "timezone", "avatar_medium", "avatar_large"} {
		if strings.Contains(string(encoded), `"`+private+`"`) {
			t.Fatalf("private field %s exposed: %s", private, encoded)
		}
	}
	// 已删除或其他用户的关系不能因先前请求成功而继续返回资料。
	s.friends = detailFriendAccess{err: gorm.ErrRecordNotFound}
	s.profiles, s.accounts, s.blocks = nil, nil, nil
	for _, uid := range []int64{10, 30} {
		resp, err := s.Detail(t.Context(), &pb.DetailReq{Uid: uid, TargetUid: 20})
		if err != nil || resp.Code != constant.FRIEND_RESULT_NOT_FOUND || resp.Data != nil {
			t.Fatalf("unowned or deleted friend detail returned: %v %v", resp, err)
		}
	}
	s.friends = detailFriendAccess{err: errors.New("database offline")}
	if resp, err := s.Detail(t.Context(), &pb.DetailReq{Uid: 10, TargetUid: 20}); err == nil || resp != nil {
		t.Fatalf("friendship failure returned profile: %v %v", resp, err)
	}
}
