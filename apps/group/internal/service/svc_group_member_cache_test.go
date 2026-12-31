package service

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	"lark/domain/cache"
	"lark/domain/repo"
	groupdto "lark/pkg/proto/dto_group"
	msgdto "lark/pkg/proto/dto_msg"
	pb "lark/pkg/proto/pb_group"
)

type versionedConversation struct {
	repo.ConversationRepository
	version uint64
}

func (r *versionedConversation) Get(context.Context, uint64) (*msgdto.Access, error) {
	return &msgdto.Access{ConvId: 9, ConvType: 2, MemberVer: r.version}, nil
}
func (r *versionedConversation) Detail(context.Context, uint64) (*groupdto.Conversation, error) {
	return &groupdto.Conversation{ConvId: 9, MemberVer: r.version, MemberCount: uint32(r.version)}, nil
}

type versionedMembers struct {
	repo.ConversationMemberRepository
	role uint32
}

func (r *versionedMembers) Get(context.Context, uint64, uint64) (*msgdto.Access, error) {
	return &msgdto.Access{MemberUid: 42}, nil
}
func (r *versionedMembers) Detail(context.Context, uint64, uint64) (*groupdto.ConversationMember, error) {
	return &groupdto.ConversationMember{MemberUid: 42, Role: r.role}, nil
}
func (r *versionedMembers) List(context.Context, uint64, uint64, int) ([]*groupdto.ConversationMember, error) {
	return []*groupdto.ConversationMember{{MemberUid: 42, Role: r.role}}, nil
}

type retainedQueryCache struct {
	cache.SocialQueryCache
	entries map[string]proto.Message
}

func (c *retainedQueryCache) Read(ctx context.Context, scope string, key string, result any, load func(context.Context) (any, error)) error {
	cached := c.entries[scope+key]
	if cached == nil {
		value, err := load(ctx)
		if err != nil {
			return err
		}
		cached = proto.Clone(value.(proto.Message))
		c.entries[scope+key] = cached
	}
	proto.Merge(result.(proto.Message), cached)
	return nil
}
func TestMemberQueriesDoNotReusePreviousMembershipVersion(t *testing.T) {
	for _, endpoint := range []string{"detail", "self_detail", "member_detail", "member_list"} {
		t.Run(endpoint, func(t *testing.T) {
			conversations := &versionedConversation{version: 1}
			members := &versionedMembers{}
			service := &groupService{
				conversations: conversations,
				members:       members,
				profiles:      &memberDisplayProfiles{},
				cache:         &retainedQueryCache{entries: make(map[string]proto.Message)},
			}
			query := func() uint64 {
				t.Helper()
				ctx := context.Background()
				switch endpoint {
				case "detail":
					response, err := service.Detail(ctx, &pb.DetailReq{Uid: 42, ConvId: 9})
					if err != nil {
						t.Fatal(err)
					}
					return response.Data.MemberVer
				case "self_detail":
					response, err := service.SelfDetail(ctx, &pb.SelfDetailReq{Uid: 42, ConvId: 9})
					if err != nil {
						t.Fatal(err)
					}
					return uint64(response.Data.Role) + 1
				case "member_detail":
					response, err := service.MemberDetail(ctx, &pb.MemberDetailReq{Uid: 42, ConvId: 9, TargetUid: 42})
					if err != nil {
						t.Fatal(err)
					}
					return uint64(response.Data.Role) + 1
				default:
					response, err := service.MemberList(ctx, &pb.MemberListReq{Uid: 42, ConvId: 9})
					if err != nil {
						t.Fatal(err)
					}
					return uint64(response.Data.Items[0].Role) + 1
				}
			}
			if got := query(); got != 1 {
				t.Fatalf("initial query=%d, want 1", got)
			}
			// A read between cache pre-deletion and transaction commit can retain old rows.
			// Keep those cached entries to model the delayed deletion window.
			conversations.version = 2
			members.role = 1
			if got := query(); got != 2 {
				t.Fatalf("query reused old membership: got %d, want 2", got)
			}
		})
	}
}
