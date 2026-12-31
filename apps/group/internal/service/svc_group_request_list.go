package service

import (
	"context"

	"lark/apps/internal/sociallist"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_group"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *groupService) requestListAccess(ctx context.Context, uid int64, convID uint64) (*pb.AccessResp, error) {
	access, err := s.publicGroupAccess(ctx, uid, convID)
	if err != nil || access.Code != 0 {
		return access, err
	}
	if !hasManagementRight(access.Data.Role, access.Data.AdminRights, constant.ConversationAdminInvite) {
		return &pb.AccessResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "没有审批权限"}, nil
	}
	return access, nil
}

func (s *groupService) loadRequestList(ctx context.Context, req *pb.RequestListReq) (*pb.RequestListResp, error) {
	limit := sociallist.PageSize(req.Limit)
	var rows []*dto.GroupRequest
	var err error
	if req.Sent {
		rows, err = s.requests.ListForApplicant(ctx, uint64(req.Uid), req.ConvId, req.Pending, req.AfterId, limit, uint64(s.nowMillis()))
	} else if req.ConvId != 0 {
		access, accessErr := s.requestListAccess(ctx, req.Uid, req.ConvId)
		if accessErr != nil {
			return nil, accessErr
		}
		if access.Code != 0 {
			return &pb.RequestListResp{Code: access.Code, Msg: access.Msg}, nil
		}
		if req.Pending {
			rows, err = s.requests.ListForGroups(ctx, []uint64{req.ConvId}, true, req.AfterId, limit, uint64(s.nowMillis()))
		} else {
			rows, err = s.requests.List(ctx, req.ConvId, req.AfterId, limit)
		}
	} else {
		ids, queryErr := s.members.ApprovalGroups(ctx, uint64(req.Uid))
		if queryErr != nil {
			return nil, status.Errorf(codes.Internal, "query approvable groups: %v", queryErr)
		}
		rows, err = s.requests.ListForGroups(ctx, ids, req.Pending, req.AfterId, limit, uint64(s.nowMillis()))
	}

	if err != nil {
		return nil, status.Errorf(codes.Internal, "query group request_list: %v", err)
	}
	data := &pb.RequestListData{HasMore: len(rows) > limit}
	if data.HasMore {
		rows = rows[:limit]
	}
	if err := s.fillRequestDisplay(ctx, rows); err != nil {
		return nil, status.Errorf(codes.Internal, "query group request_list display: %v", err)
	}
	data.Items = rows
	if len(rows) > 0 {
		data.NextId = rows[len(rows)-1].RequestId
	}
	return &pb.RequestListResp{Data: data}, nil
}

// fillRequestDisplay 批量补充申请人的公开资料，同一申请人的多条申请复用一次查询。
func (s *groupService) fillRequestDisplay(ctx context.Context, rows []*dto.GroupRequest) error {
	if len(rows) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(rows))
	byUID := make(map[int64][]*dto.GroupRequest, len(rows))
	for _, row := range rows {
		uid := int64(row.ApplicantUid)
		if _, exists := byUID[uid]; !exists {
			ids = append(ids, uid)
		}
		byUID[uid] = append(byUID[uid], row)
	}
	profiles, err := s.profiles.FindDisplay(ctx, ids)
	if err != nil {
		return err
	}
	for _, profile := range profiles {
		for _, row := range byUID[profile.Uid] {
			row.Nickname = profile.Nickname
			row.AvatarSmall = profile.AvatarSmall
		}
	}
	return nil
}

func (s *groupService) RequestList(ctx context.Context, req *pb.RequestListReq) (*pb.RequestListResp, error) {
	if req.Uid <= 0 {
		return &pb.RequestListResp{Code: constant.GROUP_RESULT_FORBIDDEN, Msg: "缺少用户身份"}, nil
	}
	return s.loadRequestList(ctx, req)
}
