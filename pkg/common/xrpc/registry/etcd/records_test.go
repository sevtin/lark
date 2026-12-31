package etcd

import (
	"context"
	"testing"
	"time"

	"go.etcd.io/etcd/api/v3/mvccpb"
	clientv3 "go.etcd.io/etcd/client/v3"
)

func TestGetServiceIgnoresInvalidRecords(t *testing.T) {
	values := []string{
		`not-json`,
		`{"id":123,"name":"health"}`,
		`{"id":"","name":"health","endpoints":["grpc://127.0.0.1:9000"]}`,
		`{"id":"../node","name":"health","endpoints":["grpc://127.0.0.1:9000"]}`,
		`{"id":"no-endpoints","name":"health"}`,
		`{"id":"other","name":"other-service","endpoints":["grpc://127.0.0.1:9000"]}`,
		`{"id":"healthy","name":"health","endpoints":["grpc://127.0.0.1:9000"]}`,
	}
	response := &clientv3.GetResponse{}
	for _, value := range values {
		response.Kvs = append(response.Kvs, &mvccpb.KeyValue{Value: []byte(value)})
	}
	client := &clientv3.Client{KV: fakeKV{get: func(context.Context, string, ...clientv3.OpOption) (*clientv3.GetResponse, error) {
		return response, nil
	}}}
	r := &Registry{client: client, ctx: context.Background(), opts: options{namespace: "/test", timeout: time.Second}}
	got, err := r.GetService(context.Background(), "health")
	if err != nil || len(got) != 1 || got[0].ID != "healthy" {
		t.Fatalf("bad records hid healthy instance: %v, %v", got, err)
	}
	response.Kvs = response.Kvs[:len(response.Kvs)-1]
	got, err = r.GetService(context.Background(), "health")
	if err != nil || len(got) != 0 {
		t.Fatalf("bad records prevented empty service snapshot: %v, %v", got, err)
	}
}
