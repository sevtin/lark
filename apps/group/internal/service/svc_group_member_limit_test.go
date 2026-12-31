package service

import (
	"testing"

	pb "lark/pkg/proto/pb_group"

	"github.com/go-playground/validator/v10"
)

func TestGroupMemberLimitBoundary(t *testing.T) {
	if defaultGroupMemberLimit != 300_000 {
		t.Fatalf("new group member limit = %d, want 300000", defaultGroupMemberLimit)
	}

	validate := validator.New()
	validate.SetTagName("binding")
	for _, tt := range []struct {
		limit uint32
		valid bool
	}{
		{limit: 300_000, valid: true},
		{limit: 300_001, valid: false},
	} {
		limit := tt.limit
		err := validate.Struct(&pb.UpdateConfigReq{ConvId: 1, MemberLimit: &limit})
		if (err == nil) != tt.valid {
			t.Fatalf("member limit %d: valid=%t, error=%v", limit, tt.valid, err)
		}
	}
}
