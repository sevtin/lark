package convaccess

import (
	"context"
	"lark/pkg/constant"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	dto "lark/pkg/proto/dto_msg"
	friend "lark/pkg/proto/pb_friend"
	group "lark/pkg/proto/pb_group"
)

type FriendClient interface {
	BatchAccess(ctx context.Context, req *friend.BatchAccessReq, opts ...grpc.CallOption) (*friend.BatchAccessResp, error)
	Access(ctx context.Context, req *friend.AccessReq, opts ...grpc.CallOption) (*friend.AccessResp, error)
	ValidateMembers(ctx context.Context, req *friend.ValidateMembersReq, opts ...grpc.CallOption) (*friend.ValidateMembersResp, error)
}

type GroupClient interface {
	BatchAccess(ctx context.Context, req *group.BatchAccessReq, opts ...grpc.CallOption) (*group.BatchAccessResp, error)
	Access(ctx context.Context, req *group.AccessReq, opts ...grpc.CallOption) (*group.AccessResp, error)
	ValidateMembers(ctx context.Context, req *group.ValidateMembersReq, opts ...grpc.CallOption) (*group.ValidateMembersResp, error)
}

// Router selects the service for the requested type and verifies the returned identity.
type Router struct {
	friends FriendClient
	groups  GroupClient
}

func New(friends FriendClient, groups GroupClient) *Router {
	return &Router{friends: friends, groups: groups}
}

type AccessResult struct {
	Code int32
	Msg  string
	Data *dto.Access
}
type MemberResult struct {
	Code    int32
	Msg     string
	Members []*dto.Member
}

func (s *Router) Access(ctx context.Context, uid int64, convID uint64, convType uint32) (*AccessResult, error) {
	return s.access(ctx, uid, convID, convType, accessOptions{})
}

// SendAccess requests the private receiver remark only for new messages.
func (s *Router) SendAccess(ctx context.Context, uid int64, convID uint64, convType uint32, includeMentionAll bool) (*AccessResult, error) {
	return s.access(ctx, uid, convID, convType, accessOptions{includeRemark: true, includeMentionAll: includeMentionAll})
}

// ReadAccess retains live membership and visibility bounds without querying private sending conditions.
func (s *Router) ReadAccess(ctx context.Context, uid int64, convID uint64, convType uint32) (*AccessResult, error) {
	return s.access(ctx, uid, convID, convType, accessOptions{readOnly: true})
}

type accessOptions struct {
	readOnly          bool
	includeRemark     bool
	includeMentionAll bool
}

func (s *Router) access(ctx context.Context, uid int64, convID uint64, convType uint32, options accessOptions) (*AccessResult, error) {
	var result *AccessResult
	switch convType {
	case constant.ConversationTypePrivate:
		response, err := s.friends.Access(ctx, &friend.AccessReq{
			Uid:           uid,
			ConvId:        convID,
			ConvType:      convType,
			ReadOnly:      options.readOnly,
			IncludeRemark: options.includeRemark,
		})
		if err != nil {
			return nil, err
		}
		if response != nil {
			result = &AccessResult{Code: response.Code, Msg: response.Msg, Data: response.Data}
		}
	case constant.ConversationTypeGroup, constant.ConversationTypeChannel:
		response, err := s.groups.Access(ctx, &group.AccessReq{Uid: uid, ConvId: convID, ConvType: convType, IncludeMentionAll: options.includeMentionAll})
		if err != nil {
			return nil, err
		}
		if response != nil {
			result = &AccessResult{Code: response.Code, Msg: response.Msg, Data: response.Data}
		}
	default:
		return nil, status.Error(codes.InvalidArgument, "unsupported conversation type")
	}
	if result == nil {
		return nil, status.Error(codes.Internal, "missing member access result")
	}
	if result.Code == 0 && (result.Data == nil || result.Data.ConvId != convID || result.Data.ConvType != convType || result.Data.MemberUid != uint64(uid)) {
		return nil, status.Error(codes.Internal, "member access projection does not match request")
	}
	return result, nil
}
func (s *Router) ValidateMembers(ctx context.Context, uid int64, convID uint64, convType uint32, uids []uint64) (*MemberResult, error) {
	switch convType {
	case constant.ConversationTypePrivate:
		response, err := s.friends.ValidateMembers(ctx, &friend.ValidateMembersReq{Uid: uid, ConvId: convID, ConvType: convType, MemberUids: uids})
		if err != nil {
			return nil, err
		}
		if response == nil {
			return nil, status.Error(codes.Internal, "missing friend members result")
		}
		return &MemberResult{Code: response.Code, Msg: response.Msg, Members: response.GetData()}, nil
	case constant.ConversationTypeGroup, constant.ConversationTypeChannel:
		response, err := s.groups.ValidateMembers(ctx, &group.ValidateMembersReq{Uid: uid, ConvId: convID, ConvType: convType, MemberUids: uids})
		if err != nil {
			return nil, err
		}
		if response == nil {
			return nil, status.Error(codes.Internal, "missing group members result")
		}
		return &MemberResult{Code: response.Code, Msg: response.Msg, Members: response.GetData()}, nil
	default:
		return nil, status.Error(codes.InvalidArgument, "unsupported conversation type")
	}
}
