#!/bin/sh
# 从仓库根目录或任意工作目录初始化本机依赖，不清空已有存储。
set -eu
cd "$(dirname "$0")/../.."
for service in redis etcd kafka; do
  container="chatly02-${service}-1"
  project=$(docker inspect -f '{{ index .Config.Labels "com.docker.compose.project" }}' "$container")
  test "$project" = chatly02
  docker start "$container" >/dev/null
  attempt=0
  until test "$(docker inspect -f '{{.State.Health.Status}}' "$container")" = healthy; do
    attempt=$((attempt + 1))
    if test "$attempt" -ge 60; then
      echo "$container did not become healthy; inspect docker logs." >&2
      exit 1
    fi
    sleep 1
  done
done
docker exec chatly02-redis-1 redis-cli ping
docker exec chatly02-etcd-1 etcdctl endpoint health
docker compose -f scripts/dev/docker-compose.yaml up -d --wait
for topic in CHAT_MSG CHAT_MSG_STORE CHAT_RELAY CHAT_GROUP_MEMBER CHAT_EVENT CHAT_EVENT_RELAY CHAT_MSG_FUNDING; do
  docker exec chatly02-kafka-1 /opt/kafka/bin/kafka-topics.sh \
    --bootstrap-server localhost:9092 --create --if-not-exists \
    --topic "$topic" --partitions 4 --replication-factor 1
done
# 批量任务携带gzip原始字节，独立Topic允许最多3MiB；不修改已有消息Topic。
for topic in CHAT_MSG_FORWARD_TASK CHAT_MSG_BATCH_FORWARD; do
  docker exec chatly02-kafka-1 /opt/kafka/bin/kafka-topics.sh \
    --bootstrap-server localhost:9092 --create --if-not-exists \
    --topic "$topic" --partitions 4 --replication-factor 1 --config max.message.bytes=3145728
done
env -u GOROOT go mod download
python3 scripts/dev/services.py build
