package ctrl_group

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"google.golang.org/grpc"

	groupclient "lark/apps/group/client"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"
)

type acceptedMembersClient struct {
	groupclient.GroupClient
	called bool
	count  int
}

func (c *acceptedMembersClient) AddMember(_ context.Context, req *pb.AddMemberReq, _ ...grpc.CallOption) (*pb.AddMemberResp, error) {
	c.called = true
	c.count = len(req.MemberUids)
	if req.Uid != 42 {
		panic("untrusted operator")
	}
	return &pb.AddMemberResp{Data: &pb.MemberTaskAcceptedData{TaskId: 9007199254740993, QueuedMemberCount: uint32(c.count)}}, nil
}
func TestAddMemberTenThousandBindingAndAcceptedData(t *testing.T) {
	for _, count := range []int{10000, 10001} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			ids := make([]uint64, count)
			for i := range ids {
				ids[i] = uint64(i + 1)
			}
			body, _ := json.Marshal(map[string]any{"conv_id": "9", "member_uids": ids, "uid": "999"})
			rpc := &acceptedMembersClient{}
			response := httptest.NewRecorder()
			ctx, _ := gin.CreateTestContext(response)
			ctx.Request = httptest.NewRequest("POST", "/api/group/add_member", bytes.NewReader(body))
			ctx.Request.Header.Set("Content-Type", "application/json")
			ctx.Set(constant.USER_UID, int64(42))
			NewGroupCtrl(rpc).AddMember(ctx)
			var envelope struct {
				Code int `json:"code"`
				Data struct {
					TaskID string `json:"task_id"`
					Queued int    `json:"queued_member_count"`
				} `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if count == 10000 {
				if !rpc.called || rpc.count != 10000 || envelope.Code != 0 || envelope.Data.TaskID != "9007199254740993" || envelope.Data.Queued != 10000 {
					t.Fatalf("accepted task data lost: %s", response.Body)
				}
			} else if rpc.called || envelope.Code == 0 {
				t.Fatalf("oversized request accepted: %s", response.Body)
			}
		})
	}
}
