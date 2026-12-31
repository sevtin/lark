package service

import (
	"context"

	"lark/apps/internal/sociallist"
	"lark/domain/po"
	"lark/pkg/common/xmysql"
	"lark/pkg/constant"
	dto "lark/pkg/proto/dto_friend"
	pb "lark/pkg/proto/pb_friend"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func (s *friendService) loadList(ctx context.Context, req *pb.ListReq) (*pb.ListResp, error) {
	tx, err := xmysql.BeginTx(ctx, s.db)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "begin friend sync: %v", err)
	}
	defer xmysql.Rollback(tx)
	state, err := s.states.LockTx(ctx, tx, uint64(req.Uid), po.UserListTypeFriend, uint64(s.nowMillis()))
	if err != nil {
		return nil, status.Errorf(codes.Internal, "lock friend sync: %v", err)
	}
	if sociallist.NeedsReset(state, req.StateId, req.AfterVer, req.Full, req.ExpectedVer) {
		return &pb.ListResp{Code: constant.FRIEND_RESULT_SYNC_RESET, Msg: "列表已变化或游标失效，请重新同步"}, nil
	}
	limit := sociallist.SyncPageSize(req.Limit)
	rows, err := s.friends.ChangesTx(ctx, tx, uint64(req.Uid), req.AfterVer, req.AfterId, req.Full, limit)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read friend sync: %v", err)
	}
	data := &pb.ListData{StateId: state.StateId, Ver: state.Ver, HasMore: len(rows) > limit}
	if data.HasMore {
		rows = rows[:limit]
	}
	if len(rows) > 0 {
		last := rows[len(rows)-1]
		data.NextVer = last.Ver
		data.NextId = last.FriendUid
	}
	if !data.HasMore {
		data.NextVer = state.Ver
		data.NextId = ^uint64(0)
	}
	ids := make([]uint64, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.FriendUid)
	}
	blockedUIDs, err := s.blocks.FindBlockedTx(ctx, tx, uint64(req.Uid), ids)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "read friend sync blacklist: %v", err)
	}
	blocked := make(map[uint64]bool, len(blockedUIDs))
	for _, uid := range blockedUIDs {
		blocked[uid] = true
	}
	data.Items = make([]*dto.Friend, 0, len(rows))
	for _, row := range rows {
		row.Blocked = blocked[row.FriendUid]
		// 游标按原始候选推进；全量不展示黑名单，增量保留移除标记。
		if req.Full && row.Blocked {
			continue
		}
		data.Items = append(data.Items, row)
	}
	if err := xmysql.Commit(tx); err != nil {
		return nil, status.Errorf(codes.Internal, "commit friend sync: %v", err)
	}
	if err := s.fillDisplay(ctx, data.Items); err != nil {
		return nil, status.Errorf(codes.Internal, "read friend display profiles: %v", err)
	}
	return &pb.ListResp{Data: data}, nil
}

func (s *friendService) List(ctx context.Context, req *pb.ListReq) (*pb.ListResp, error) {
	key, err := proto.MarshalOptions{Deterministic: true}.Marshal(req)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "encode list cache key: %v", err)
	}
	resp := new(pb.ListResp)
	if err := s.cache.Read(ctx, "friend", "List:"+string(key), resp, func(loadCtx context.Context) (any, error) { return s.loadList(loadCtx, req) }); err != nil {
		return nil, status.Errorf(codes.Internal, "query friend list: %v", err)
	}
	return resp, nil
}
