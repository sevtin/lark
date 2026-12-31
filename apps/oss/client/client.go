package client

import (
	"google.golang.org/grpc"

	"lark/pkg/proto/pb_oss"
)

type OSSClient interface{ pb_oss.OSSServiceClient }

func NewOSSClient(conn *grpc.ClientConn) OSSClient { return pb_oss.NewOSSServiceClient(conn) }
