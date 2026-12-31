package service

import (
	"context"
	"errors"
	"lark/domain/repo"
	"lark/pkg/proto/dto_friend"
	"lark/pkg/proto/dto_user"
	"testing"
)

type displayProfiles struct {
	repo.UserProfileRepository
	ids   []int64
	err   error
	calls int
}

func (r *displayProfiles) FindDisplay(_ context.Context, ids []int64) ([]*dto_user.UserDisplay, error) {
	r.calls++
	r.ids = ids
	return []*dto_user.UserDisplay{{Uid: 2, Nickname: "公开昵称", AvatarSmall: "avatar"}}, r.err
}
func TestFillDisplay(t *testing.T) {
	profiles := &displayProfiles{}
	s := &friendService{profiles: profiles}
	rows := []*dto_friend.Friend{{FriendUid: 2, Remark: "本人备注"}, {FriendUid: 3, DeletedTs: 1}, {FriendUid: 4}}
	if err := s.fillDisplay(context.Background(), rows); err != nil {
		t.Fatal(err)
	}
	if profiles.calls != 1 || len(profiles.ids) != 2 || profiles.ids[0] != 2 || profiles.ids[1] != 4 {
		t.Fatalf("expected one batch excluding tombstones: %+v", profiles)
	}
	if rows[0].Nickname != "公开昵称" || rows[0].AvatarSmall != "avatar" || rows[0].Remark != "本人备注" || rows[2].Nickname != "" {
		t.Fatalf("unexpected display merge: %+v", rows)
	}
	if err := s.fillDisplay(context.Background(), rows[1:2]); err != nil || profiles.calls != 1 {
		t.Fatal("tombstone page must not load profiles")
	}
	profiles.err = errors.New("database unavailable")
	if err := s.fillDisplay(context.Background(), rows); !errors.Is(err, profiles.err) {
		t.Fatalf("expected profile failure, got %v", err)
	}
}
