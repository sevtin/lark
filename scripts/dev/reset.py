#!/usr/bin/env python3
"""删除独立 swallow 开发库，重建两库并初始化十万好友；服务保持停止。"""
from pathlib import Path
import re
import subprocess

ROOT = Path(__file__).resolve().parents[2]
CONTAINER = 'swallow-dev-mysql-1'
KAFKA_CONTAINER = 'chatly02-kafka-1'
CONSUMER_TOPICS = {
    'msg_store': ('CHAT_MSG', 'CHAT_MSG_BATCH_FORWARD', 'CHAT_MSG_FUNDING'),
    'msg-batch-forward': ('CHAT_MSG_FORWARD_TASK',),
    'group_member': ('CHAT_GROUP_MEMBER',),
    'relay': ('CHAT_MSG_STORE', 'CHAT_EVENT'),
    'gateway-1': ('CHAT_RELAY', 'CHAT_EVENT_RELAY'),
}


def check_kafka_container():
    project = subprocess.check_output([
        'docker', 'inspect', '-f', '{{ index .Config.Labels "com.docker.compose.project" }}',
        KAFKA_CONTAINER,
    ], text=True).strip()
    if project != 'chatly02':
        raise SystemExit('Refusing to reset offsets outside the shared chatly02 Kafka')


def reset_consumer_offsets():
    for group, topics in CONSUMER_TOPICS.items():
        for topic in topics:
            subprocess.run([
                'docker', 'exec', KAFKA_CONTAINER,
                '/opt/kafka/bin/kafka-consumer-groups.sh',
                '--bootstrap-server', 'localhost:9092',
                '--group', group, '--topic', topic,
                '--reset-offsets', '--to-latest', '--execute',
            ], check=True, stdout=subprocess.DEVNULL)


def main():
    project = subprocess.check_output([
        'docker', 'inspect', '-f', '{{ index .Config.Labels "com.docker.compose.project" }}',
        CONTAINER,
    ], text=True).strip()
    if project != 'swallow-dev':
        raise SystemExit('Refusing to reset a container outside swallow-dev')
    check_kafka_container()
    subprocess.run(['python3', 'scripts/dev/services.py', 'stop'], cwd=ROOT, check=True)
    script = (ROOT / 'scripts/mysql/reset_all.sql').read_text()
    script = re.sub(r'^SOURCE (scripts/mysql/[^;]+);$',
                    lambda match: (ROOT / match[1]).read_text(), script, flags=re.M)
    for name in ('scripts/dev/mysql-grants.sql', 'scripts/dev/mysql-state.sql',
                 'scripts/mysql/seed_dev.sql'):
        script += '\n' + (ROOT / name).read_text()
    subprocess.run([
        'docker', 'exec', '-i', CONTAINER, 'sh', '-c',
        'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql -uroot --default-character-set=utf8mb4',
    ], input=script, text=True, check=True)
    reset_consumer_offsets()
    print('Rebuilt chat/message: 100001 users, first phone +86 13000000001, 100000 friends.')
    print('Swallow Kafka consumer offsets moved to latest for the new data epoch.')
    print('Services are stopped. Start with: python3 scripts/dev/services.py start')


if __name__ == '__main__':
    main()
