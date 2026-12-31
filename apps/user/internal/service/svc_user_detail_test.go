package service

import (
	"context"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	frienddto "lark/pkg/proto/dto_friend"
	"strings"
	"testing"

	"github.com/bytedance/sonic"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/domain/repo"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_user"
	pb "lark/pkg/proto/pb_user"
)

type detailAccounts struct {
	repo.UserAccountRepository
	contactCalls, identityCalls int
	contactUID                  int64
	err                         error
}

func (r *detailAccounts) ProfileContact(_ context.Context, uid int64) (*dto.UserAccountContact, error) {
	r.contactCalls++
	r.contactUID = uid
	return &dto.UserAccountContact{AccountId: "alice", CountryCode: "+86", Phone: "13812345678"}, r.err
}

func (r *detailAccounts) Identity(context.Context, int64) (*dto.UserAccountIdentity, error) {
	r.identityCalls++
	return &dto.UserAccountIdentity{AccountId: "alice"}, r.err
}

func (*detailAccounts) Find(context.Context, string, string, string) (*dto.UserID, error) {
	return &dto.UserID{Uid: 43}, nil
}

type detailProfiles struct{ repo.UserProfileRepository }

func (detailProfiles) Get(_ context.Context, uid int64) (*dto.UserProfile, error) {
	return &dto.UserProfile{Uid: uid, Nickname: "Alice"}, nil
}

type detailSearchConfig struct{ repo.UserConfigRepository }

func (detailSearchConfig) SearchPolicy(context.Context, int64) (*dto.UserSearchPolicy, error) {
	return &dto.UserSearchPolicy{AllowAccountIdSearch: true}, nil
}

type hiddenSearchConfig struct{ repo.UserConfigRepository }

func (hiddenSearchConfig) SearchPolicy(context.Context, int64) (*dto.UserSearchPolicy, error) {
	return &dto.UserSearchPolicy{}, nil
}

func TestSearchPrivacySwitchesReturnSameChineseNotFoundWithoutLoadingProfile(t *testing.T) {
	for _, req := range []*pb.SearchReq{
		{Uid: 42, AccountId: "alice"},
		{Uid: 42, CountryCode: "+86", Phone: "13000000015"},
	} {
		s := &userService{accountRepo: new(detailAccounts), configRepo: hiddenSearchConfig{}}
		response, err := s.Search(t.Context(), req)
		if err != nil || response.Code != constant.USER_RESULT_NOT_FOUND || response.Msg != "未找到匹配用户" || response.Data != nil {
			t.Fatalf("privacy flag disclosed a profile or returned English: %v %v", response, err)
		}
	}
}

func (detailProfiles) GetPublic(_ context.Context, uid int64) (*dto.PublicProfile, error) {
	return &dto.PublicProfile{Uid: uid, Nickname: "Alice", Bio: "公开签名", Gender: 1, BirthDate: "2000-01-02", CityId: 1, AvatarSmall: "public.png"}, nil
}

type searchFriends struct{ repo.FriendRepository }

func (searchFriends) IsActive(context.Context, uint64, uint64) (bool, error) { return true, nil }

type searchBlocks struct{ repo.UserBlockRepository }

func (searchBlocks) Get(_ context.Context, uid uint64, target uint64) (*frienddto.UserBlock, error) {
	if uid == 42 && target == 43 {
		return &frienddto.UserBlock{}, nil
	}
	return nil, gorm.ErrRecordNotFound
}
func TestDetailOnlyReturnsMaskedPhoneToItsOwner(t *testing.T) {
	for _, target := range []int64{0, 42, 43} {
		accounts := new(detailAccounts)
		s := &userService{accountRepo: accounts, profileRepo: detailProfiles{}}
		response, err := s.Detail(t.Context(), &pb.DetailReq{Uid: 42, TargetUid: target})
		if target == 43 {
			if err != nil || response.Code != constant.USER_RESULT_FORBIDDEN || response.Data != nil || accounts.contactCalls != 0 || accounts.identityCalls != 0 {
				t.Fatalf("foreign detail disclosed: %v %v", response, err)
			}
			continue
		}
		if err != nil || response.Code != 0 {
			t.Fatalf("detail: %v %v", response, err)
		}
		data := response.Data
		if target == 43 {
			if data.Phone != "" || data.CountryCode != "" || accounts.contactCalls != 0 || accounts.identityCalls != 1 {
				t.Fatalf("other user's contact was queried or disclosed: %v", data)
			}
		} else if data.Phone != "138****5678" || data.CountryCode != "+86" || accounts.contactCalls != 1 || accounts.identityCalls != 0 || accounts.contactUID != 42 {
			t.Fatalf("owner's phone was not masked: %v", data)
		}
		encoded, err := sonic.Marshal(response)
		if err != nil || strings.Contains(string(encoded), "13812345678") {
			t.Fatalf("raw phone in response: %s %v", encoded, err)
		}
	}
}

func TestSearchDoesNotQueryOrReturnPhone(t *testing.T) {
	accounts := new(detailAccounts)
	s := &userService{accountRepo: accounts, profileRepo: detailProfiles{}, configRepo: detailSearchConfig{}, friends: searchFriends{}, blocks: searchBlocks{}}
	response, err := s.Search(t.Context(), &pb.SearchReq{Uid: 42, AccountId: "alice"})
	if err != nil || response.GetCode() != 0 || accounts.contactCalls != 0 {
		t.Fatalf("search disclosed contact information: %v %v", response, err)
	}
	encoded, err := sonic.Marshal(response.Data)
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(encoded, &fields) != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"uid", "account_id", "nickname", "bio", "gender", "birth_date", "city_id", "avatar_small", "is_friend", "blocked", "blocked_by"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("missing %s", key)
		}
	}
	if len(fields) != 11 || !response.Data.IsFriend || !response.Data.Blocked || response.Data.BlockedBy {
		t.Fatalf("unexpected public search result: %s", encoded)
	}

}

func TestDetailContactFailuresPreserveBusinessAndStorageErrors(t *testing.T) {
	accounts := &detailAccounts{err: repo.ErrNotFound}
	s := &userService{accountRepo: accounts, profileRepo: detailProfiles{}}
	response, err := s.Detail(t.Context(), &pb.DetailReq{Uid: 42})
	if err != nil || response.GetCode() != constant.USER_RESULT_NOT_FOUND {
		t.Fatalf("missing contact: %v %v", response, err)
	}
	accounts.err = errors.New("database offline")
	response, err = s.Detail(t.Context(), &pb.DetailReq{Uid: 42})
	if response != nil || status.Code(err) != codes.Internal {
		t.Fatalf("contact query failed open: %v %v", response, err)
	}
}

func TestMaskProfilePhoneBounds(t *testing.T) {
	for _, test := range []struct{ phone, want string }{
		{"", ""}, {"123", "***"}, {"1234", "****"}, {"12345", "****5"},
		{"12345678", "****5678"}, {"9012345678", "90****5678"},
		{"13812345678", "138****5678"}, {"123456789012345", "123********2345"},
	} {
		if got := maskProfilePhone(test.phone); got != test.want {
			t.Errorf("mask %q: got %q, want %q", test.phone, got, test.want)
		}
	}
}

func TestPhoneIsNotAnUpdateParameter(t *testing.T) {
	fields := (&pb.UpdateReq{}).ProtoReflect().Descriptor().Fields()
	if fields.ByName("phone") != nil || fields.ByName("country_code") != nil {
		t.Fatal("profile update must not expose phone modification")
	}
}
