package service

import (
	"context"

	"lark/pkg/proto/pb_oss"
)

type ResourceStorage interface {
	Save(ctx context.Context, name string, content []byte) (string, error)
	Exists(id string) (bool, error)
	URL(id string) string
}

type OSSService struct {
	pb_oss.UnimplementedOSSServiceServer
	storage ResourceStorage
}

func NewOSSService(storage ResourceStorage) *OSSService {
	return &OSSService{storage: storage}
}
