package sociallist

import dto "lark/pkg/proto/dto_friend"

const (
	// defaultPageSize 是未提供分页条数时返回的默认记录数。
	defaultPageSize uint32 = 50
	// maxPageSize 是普通好友和群查询每页可返回的最大记录数。
	maxPageSize uint32 = 200
	// maxSyncPageSize 是好友和群列表同步每页可返回的最大记录数。
	maxSyncPageSize uint32 = 500
)

func PageSize(limit uint32) int {
	if limit == 0 {
		return int(defaultPageSize)
	}
	return int(min(limit, maxPageSize))
}

func SyncPageSize(limit uint32) int {
	if limit == 0 {
		return int(defaultPageSize)
	}
	return int(min(limit, maxSyncPageSize))
}

// NeedsReset 判断游标能否继续读取当前代次和版本的列表。
func NeedsReset(state *dto.UserListState, stateID uint64, afterVersion uint64, full bool, expectedVersion *uint64) bool {
	if stateID != 0 && stateID != state.StateId || afterVersion > state.Ver {
		return true
	}
	if !full && (afterVersion < state.FloorVer || stateID == 0 && afterVersion > 0) {
		return true
	}
	return expectedVersion != nil && *expectedVersion != state.Ver
}
