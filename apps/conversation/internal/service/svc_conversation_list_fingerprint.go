package service

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"sort"

	"google.golang.org/protobuf/proto"

	group "lark/pkg/proto/dto_group"
	dto "lark/pkg/proto/dto_msg"
)

func (v *conversationSource) listFingerprint() (string, error) {
	parts := []proto.Message{v.info, v.settings}
	return v.hashSource(parts)
}
func (v *conversationSource) projectionFingerprint() (string, error) {
	// 个人删除与消息变更在msg_store同一事务推进head.EventSeq；纯已读只推进read。
	// 预览不依赖已读位置和计数，恢复前后仍核对完整消息源防止跨版本发布。
	preview := *v
	preview.read = nil
	return preview.hashSource([]proto.Message{&dto.MemberBoundary{ClearSeq: v.historyLower()}, &group.ConversationListInfo{ConvType: v.info.ConvType}})
}
func (v *conversationSource) hashSource(parts []proto.Message) (string, error) {
	hash := sha256.New()
	hash.Write([]byte("member-count:" + v.epoch))
	parts = append(parts, v.head, v.read)
	pointers := append([]*dto.SummaryPointer(nil), v.pointers...)
	sort.Slice(pointers, func(i, j int) bool { return pointers[i].AudienceUid < pointers[j].AudienceUid })
	for _, pointer := range pointers {
		parts = append(parts, pointer)
	}
	for _, part := range parts {
		raw, err := proto.MarshalOptions{Deterministic: true}.Marshal(part)
		if err != nil {
			return "", err
		}
		var size [8]byte
		binary.LittleEndian.PutUint64(size[:], uint64(len(raw)))
		hash.Write(size[:])
		hash.Write(raw)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
