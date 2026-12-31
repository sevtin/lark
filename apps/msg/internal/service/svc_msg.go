package service

import (
	"context"
	"errors"
	"strconv"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"gorm.io/gorm"

	"lark/apps/internal/convaccess"
	userclient "lark/apps/user/client"
	"lark/domain/repo"
	"lark/pkg/common/xsnowflake"
	"lark/pkg/msgpolicy"
	"lark/pkg/msgwire"
	mq "lark/pkg/proto/pb_mq"
	pb "lark/pkg/proto/pb_msg"
)

type MsgService interface{ pb.MsgServiceServer }
type Publisher interface {
	EnQueue(message proto.Message, key string) (int32, int64, error)
}
type msgService struct {
	pb.UnimplementedMsgServiceServer
	users          userclient.UserClient
	routing        *convaccess.Router
	reader         *messageReader
	heads          repo.MessageCommitHeadRepository
	state          repo.ServiceStateRepository
	receipts       repo.MessageRequestReceiptRepository
	publisher      Publisher
	batchPublisher BatchPublisher
	newID          func() uint64
}

func NewMsgService(d ReadDependencies, publisher Publisher) MsgService {
	routing := convaccess.New(d.Friend, d.Group)
	return &msgService{
		users:   d.User,
		routing: routing,
		reader: &messageReader{
			routing:    routing,
			messages:   d.MessageCache,
			repository: d.Messages,
			rules:      d.Rules,
			deletes:    d.Deletes,
		},
		heads:          d.Heads,
		state:          d.State,
		receipts:       d.Receipts,
		publisher:      publisher,
		batchPublisher: d.BatchPublisher,
		newID:          func() uint64 { return uint64(xsnowflake.NewSnowflakeID()) },
	}
}
func (s *msgService) enqueue(ctx context.Context, c *mq.MsgCommand) (*pb.AcceptedData, error) {
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	req, _, uuid := msgpolicy.RequestOf(c)
	envelope, err := msgwire.Command(c)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	if _, _, err := s.publisher.EnQueue(envelope, strconv.FormatUint(req.GetConvId(), 10)); err != nil {
		return nil, status.Error(codes.Unavailable, "Kafka确认失败，结果可能未知；请使用原幂等号重试")
	}
	return &pb.AcceptedData{RequestUuid: uuid, Accepted: true}, nil
}

func (s *msgService) priorReceipt(ctx context.Context, command *mq.MsgCommand) (bool, error) {
	req, operation, uuid := msgpolicy.RequestOf(command)
	epoch, err := s.state.Epoch(ctx)
	if err != nil {
		return false, storageError(err)
	}
	if req.GetExpectedServerEpoch() != epoch {
		return false, status.Error(codes.FailedPrecondition, "服务端数据代次不匹配")
	}
	receipt, err := s.receipts.Get(ctx, uint64(req.GetUid()), operation, uuid)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, storageError(err)
	}
	hash, err := msgpolicy.RequestHash(req)
	if err != nil {
		return false, storageError(err)
	}
	if receipt.ConvId != req.GetConvId() || receipt.RequestHash != hash {
		return false, status.Error(codes.AlreadyExists, "幂等号已用于其他请求")
	}
	return true, nil
}
