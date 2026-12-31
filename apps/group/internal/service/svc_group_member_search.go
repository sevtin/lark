package service

import (
	"context"
	"strings"
	"unicode/utf8"

	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const memberSearchLimit = 20
const memberSearchKeywordMaxRunes = 64

// MemberSearch serves the @ picker without expanding or caching the whole group.
func (s *groupService) MemberSearch(ctx context.Context, req *pb.MemberSearchReq) (*pb.MemberSearchResp, error) {
	keyword := strings.TrimSpace(req.Keyword)
	if utf8.RuneCountInString(keyword) > memberSearchKeywordMaxRunes {
		return nil, status.Error(codes.InvalidArgument, "member search keyword is too long")
	}
	access, err := s.publicGroupAccess(ctx, req.Uid, req.ConvId)
	if err != nil {
		return nil, err
	}
	if access.Code != 0 {
		return &pb.MemberSearchResp{Code: access.Code, Msg: access.Msg}, nil
	}
	canMentionAll, err := s.mentionAllAllowed(ctx, req.ConvId, access.Data.Role)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "check mention-all permission: %v", err)
	}
	items, err := s.memberSearch.Search(ctx, req.ConvId, uint64(req.Uid), keyword, memberSearchLimit)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "search group members: %v", err)
	}
	return &pb.MemberSearchResp{Data: &pb.MemberSearchData{
		Items: items, CanMentionAll: canMentionAll,
	}}, nil
}
