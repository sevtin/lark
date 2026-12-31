package service

import (
	"context"
	"lark/domain/po"

	"lark/apps/internal/sociallist"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	pb "lark/pkg/proto/pb_group"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func (s *groupService) loadList(ctx context.Context, req *pb.ListReq) (*pb.ListResp, error) {
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin group sync: %v", err)
	}
	defer xmysql.Rollback(tx)
	state, err := s.states.LockTx(ctx, tx, uint64(req.Uid), po.UserListTypeGroup, uint64(s.nowMillis()))
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock group sync: %v", err)
	}
	if sociallist.NeedsReset(state, req.StateId, req.AfterVer, req.Full, req.ExpectedVer) {
		return &pb.ListResp{Code: constant.GROUP_RESULT_SYNC_RESET, Msg: "列表已变化或游标失效，请重新同步"}, nil
	}
	limit := sociallist.SyncPageSize(req.Limit)
	rows, err := s.personal.ChangesTx(ctx, tx, uint64(req.Uid), req.AfterVer, req.AfterId, req.Full, limit)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read group sync: %v", err)
	}
	data := &pb.ListData{StateId: state.StateId, Ver: state.Ver, HasMore: len(rows) > limit}
	if data.HasMore {
		rows = rows[:limit]
	}
	data.Items = rows
	if len(rows) > 0 {
		last := rows[len(rows)-1]
		data.NextVer = last.GroupVer
		data.NextId = last.ConvId
	}
	if !data.HasMore {
		data.NextVer = state.Ver
		data.NextId = ^uint64(0)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit group sync: %v", err)
	}
	ids := make([]uint64, 0, len(rows))
	for _, row := range rows {
		if row.RemovedTs == 0 {
			ids = append(ids, row.ConvId)
		}
	}
	data.Groups, err = s.conversations.FindDetails(ctx, ids)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "query group list metadata: %v", err)
	}
	return &pb.ListResp{Data: data}, nil
}

func (s *groupService) List(ctx context.Context, req *pb.ListReq) (*pb.ListResp, error) {
	key, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode list cache key: %v", err)
	}
	resp := new(pb.ListResp)
	if err := s.cache.Read(ctx, "group", "List:"+string(key), resp, func(loadCtx context.Context) (any, error) { return s.loadList(loadCtx, req) }); err != nil {
		return nil, status.Errorf(codes.Internal, "query group list: %v", err)
	}
	return resp, nil
}
