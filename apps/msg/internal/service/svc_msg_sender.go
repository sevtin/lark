package service

import (
	"context"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"lark/apps/internal/convaccess"
	"lark/pkg/msgpolicy"
	dto "lark/pkg/proto/dto_msg"
	"lark/pkg/proto/dto_user"
	mq "lark/pkg/proto/pb_mq"
	user "lark/pkg/proto/pb_user"
)

// 发送权限及发送者资料相互独立，任一 RPC 失败均不入队。
func (s *msgService) sendAccess(ctx context.Context, uid int64, convID uint64, convType uint32, includeMentionAll bool) (*convaccess.AccessResult, *dto_user.UserDisplay, error) {
	jobs, queryCtx := errgroup.WithContext(ctx)
	var access *convaccess.AccessResult
	var profile *dto_user.UserDisplay
	jobs.Go(func() error {
		var err error
		access, err = s.routing.SendAccess(queryCtx, uid, convID, convType, includeMentionAll)
		return err
	})
	jobs.Go(func() error {
		resp, err := s.users.SenderDisplay(queryCtx, &user.SenderDisplayReq{Uid: uid})
		if err != nil {
			return err
		}
		if resp.GetCode() != 0 || resp.GetData().GetUid() != uid {
			return status.Error(codes.Internal, "sender display does not match request")
		}
		profile = resp.Data
		return nil
	})
	if err := jobs.Wait(); err != nil {
		return nil, nil, err
	}
	return access, profile, nil
}

func senderCommand(access *dto.Access, profile *dto_user.UserDisplay) *mq.MsgCommand {
	name := msgpolicy.SenderName(access, profile.Nickname)
	return &mq.MsgCommand{
		MemberVer:    access.MemberVer,
		ReceiverUid:  privateReceiver(access, access.MemberUid),
		ConvType:     access.ConvType,
		SenderName:   name,
		SenderAvatar: profile.AvatarSmall,
	}
}
