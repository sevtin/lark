package msgpolicy

import (
	dto "lark/pkg/proto/dto_msg"
	msg "lark/pkg/proto/pb_msg"
)

// HistoryLower returns the exclusive lower bound for a visible message SEQ.
func HistoryLower(minVisibleSeq uint64, clearSeq uint64) uint64 {
	if minVisibleSeq > 0 {
		return max(clearSeq, minVisibleSeq-1)
	}
	return clearSeq
}

func AccessHistoryLower(access *dto.Access) uint64 {
	return HistoryLower(access.MinVisibleSeq, max(access.ClearSeq, access.MemberClearSeq))
}

// MessageOrigin is the original position of a recall notice, or its own SEQ.
func MessageOrigin(seq uint64, kind uint32, refSeq uint64) uint64 {
	if kind == uint32(msg.MsgType_MSG_TYPE_OPERATION_TIP) && refSeq > 0 {
		return refSeq
	}
	return seq
}

func InHistoryRange(seq uint64, origin uint64, lower uint64, status uint32) bool {
	return status == uint32(msg.MsgStatus_MSG_STATUS_NORMAL) && origin > lower && origin <= seq
}

const (
	VisibilityAllMembers uint32 = iota
	VisibilitySelectedMembers
)

func RequiresAudience(convType uint32, scope uint32) bool {
	return convType != 1 && scope != VisibilityAllMembers
}

// HistoryVisibility 按判定顺序记录历史候选的首个过滤原因。零值不允许读取正文。
type HistoryVisibility uint8

const (
	HistoryOutsideRange HistoryVisibility = iota
	HistoryDeleted
	HistoryOutsideAudience
	HistoryVisible
)

func CheckHistoryVisibility(row *dto.ListMessage, lower uint64, convType uint32, deleted map[uint64]bool, inAudience bool) HistoryVisibility {
	origin := MessageOrigin(row.MsgSeq, row.MsgType, row.RefSeq)
	switch {
	case !InHistoryRange(row.MsgSeq, origin, lower, row.Status):
		return HistoryOutsideRange
	case deleted[row.MsgSeq] || deleted[origin]:
		return HistoryDeleted
	case RequiresAudience(convType, row.VisibilityScope) && !inAudience:
		return HistoryOutsideAudience
	default:
		return HistoryVisible
	}
}

const (
	UnreadNone uint32 = iota
	UnreadAllVisible
	UnreadSelectedVisible
)

// CountsUnread applies the counting policy after checking history visibility.
func CountsUnread(mode uint32, senderUID uint64, uid uint64, targeted bool) bool {
	return senderUID != uid && (mode == UnreadAllVisible || mode == UnreadSelectedVisible && targeted)
}
