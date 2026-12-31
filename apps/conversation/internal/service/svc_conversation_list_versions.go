package service

import (
	"context"

	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/proto"

	group "lark/pkg/proto/dto_group"
)

// 重建个人行可能复用 state_ver。首次读取和发布前均将创建时间、历史边界纳入详情指纹。
func (s *conversationService) detailSources(ctx context.Context, uid int64, ids []uint64) ([]*conversationSource, error) {
	var shared []*group.ConversationVersion
	var personal []*group.UserConversationVersion
	var messages *messageListSource
	jobs, loadCtx := errgroup.WithContext(ctx)
	jobs.Go(func() error {
		var err error
		shared, err = s.conversations.FindVersions(loadCtx, ids)
		return err
	})
	jobs.Go(func() error {
		var err error
		personal, err = s.query.Users.FindVersions(loadCtx, uint64(uid), ids)
		return err
	})
	jobs.Go(func() error {
		var err error
		messages, err = s.readMessageSources(loadCtx, uid, ids, true)
		return err
	})
	if err := jobs.Wait(); err != nil {
		return nil, err
	}
	sharedByID := make(map[uint64]*group.ConversationVersion, len(shared))
	personalByID := make(map[uint64]*group.UserConversationVersion, len(personal))
	for _, row := range shared {
		sharedByID[row.ConvId] = row
	}
	for _, row := range personal {
		personalByID[row.ConvId] = row
	}
	views := make([]*conversationSource, len(ids))
	for i, id := range ids {
		shared, personal := sharedByID[id], personalByID[id]
		if shared == nil || personal == nil {
			continue
		}
		v := &conversationSource{info: &group.ConversationListInfo{ConvId: id}}
		v.setMessageState(messages)
		v.pointers = nil
		version, err := v.hashSource([]proto.Message{shared, personal})
		if err != nil {
			return nil, err
		}
		v.version = "detail-v6:" + version
		views[i] = v
	}
	return views, nil
}

func sourceIDs(views []*conversationSource) []uint64 {
	ids := make([]uint64, 0, len(views))
	for _, v := range views {
		if v != nil {
			ids = append(ids, v.info.ConvId)
		}
	}
	return ids
}

func (s *conversationService) hydrateDetails(ctx context.Context, uid int64, views []*conversationSource) error {
	ids := sourceIDs(views)
	if len(ids) == 0 {
		return nil
	}
	full, messages, err := s.loadSources(ctx, uid, ids, false)
	if err != nil {
		return err
	}
	byID := make(map[uint64]*conversationSource, len(full))
	for _, v := range full {
		if v != nil {
			byID[v.info.ConvId] = v
		}
	}
	for _, v := range views {
		if v == nil {
			continue
		}
		row := byID[v.info.ConvId]
		if row == nil {
			return errListChanged
		}
		v.info, v.settings = row.info, row.settings
		v.setMessageState(messages)
		version, err := v.projectionFingerprint()
		if err != nil {
			return err
		}
		v.projectionVersion = version
	}
	return nil
}

func (s *conversationService) validateDetails(ctx context.Context, uid int64, views []*conversationSource) error {
	ids := sourceIDs(views)
	if len(ids) == 0 {
		return nil
	}
	after, err := s.detailSources(ctx, uid, ids)
	if err != nil {
		return err
	}
	versions := make(map[uint64]string, len(after))
	for _, v := range after {
		if v != nil {
			versions[v.info.ConvId] = v.version
		}
	}
	for _, v := range views {
		if v != nil && versions[v.info.ConvId] != v.version {
			return errListChanged
		}
	}
	return nil
}
