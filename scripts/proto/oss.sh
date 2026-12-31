#!/bin/sh
set -eu
cd "$(dirname "$0")/../.."
protoc -I . --go_out=. --go_opt=module=lark --go-grpc_out=. --go-grpc_opt=module=lark pkg/proto/pb_oss/oss.proto
