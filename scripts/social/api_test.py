#!/usr/bin/env python3
"""Run all friend/group HTTP APIs against five real services and a throwaway MySQL.

Prerequisite: docker compose -p swallow-social-test -f
scripts/mysql/docker-compose.user-test.yaml up -d --wait.
Only that tmpfs test container is initialized. Redis/etcd use random namespaces.
"""
import concurrent.futures
from contextlib import contextmanager
import json
import hashlib
import re
import os
from pathlib import Path
import signal
import socket
import subprocess
import tempfile
import time
import urllib.parse
import urllib.request
import uuid

ROOT = Path(__file__).resolve().parents[2]
VERIFICATION_CODE = re.search(r"development_code: ['\"]?([0-9]{6})", (ROOT / 'configs/user.yaml').read_text())[1]
COMPOSE = ['docker', 'compose', '-p', 'swallow-social-test', '-f',
           'scripts/mysql/docker-compose.user-test.yaml']


def free_port():
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        return sock.getsockname()[1]


def require_test_database(inspected):
    labels = inspected.get('Config', {}).get('Labels') or {}
    tmpfs = inspected.get('HostConfig', {}).get('Tmpfs') or {}
    if labels.get('com.docker.compose.project') != 'swallow-social-test' or '/var/lib/mysql' not in tmpfs:
        raise RuntimeError('Refusing to initialize a database outside the dedicated tmpfs test container')


def wait_test_database():
    command = COMPOSE + ['exec', '-T', 'mysql', 'mysql', '--protocol=TCP', '-h127.0.0.1', '-uroot', '-pswallow-test', '-e', 'SELECT 1']
    deadline = time.monotonic() + 30
    while True:
        try:
            result = subprocess.run(command, cwd=ROOT, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=2)
            if result.returncode == 0:
                return
        except subprocess.TimeoutExpired:
            pass
        if time.monotonic() >= deadline:
            raise RuntimeError('Dedicated test MySQL did not become ready over TCP')
        time.sleep(.2)


@contextmanager
def isolated_kafka(namespace):
    kafka_port = free_port()
    env = dict(os.environ, SOCIAL_TEST_KAFKA_PORT=str(kafka_port))
    compose = ['docker', 'compose', '-p', namespace, '-f',
               str(ROOT / 'scripts/social/docker-compose.kafka-test.yaml')]
    def dc(*args, **kwargs):
        return subprocess.run(compose + list(args), env=env, cwd=ROOT, check=True,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, **kwargs)
    try:
        dc('up', '-d')
        deadline = time.monotonic() + 60
        while True:
            try:
                dc('exec', '-T', 'kafka', '/opt/kafka/bin/kafka-topics.sh',
                   '--bootstrap-server', 'localhost:9092', '--list', timeout=5)
                break
            except (subprocess.CalledProcessError, subprocess.TimeoutExpired):
                if time.monotonic() >= deadline:
                    raise RuntimeError('Dedicated social-test Kafka did not become ready')
                time.sleep(.2)
        for topic in ('CHAT_MSG', 'CHAT_EVENT'):
            dc('exec', '-T', 'kafka', '/opt/kafka/bin/kafka-topics.sh', '--bootstrap-server',
               'localhost:9092', '--create', '--if-not-exists', '--topic', topic,
               '--partitions', '4', '--replication-factor', '1')
        container = dc('ps', '-q', 'kafka').stdout.decode().strip()
        yield container, f'127.0.0.1:{kafka_port}'
    finally:
        dc('down')


def run():
    inspected = json.loads(subprocess.check_output(
        ['docker', 'inspect', 'swallow-social-test-mysql-1']))[0]
    require_test_database(inspected)
    wait_test_database()
    subprocess.run(COMPOSE + ['exec', '-T', 'mysql', 'mysql', '-uroot', '-pswallow-test', '-e', 'DROP DATABASE IF EXISTS chat; DROP DATABASE IF EXISTS message;'], cwd=ROOT, check=True, stdout=subprocess.DEVNULL)
    for schema in ('schema_user.sql', 'schema_conversation.sql', 'schema_friend.sql',
                   'schema_group.sql', 'schema_user_list.sql', 'schema_message.sql',
                   'schema_message_relation.sql', 'schema_wallet.sql'):
        subprocess.run(COMPOSE + ['exec', '-T', 'mysql', 'mysql', '-uroot', '-pswallow-test'],
                       input=(ROOT / 'scripts/mysql' / schema).read_bytes(), cwd=ROOT, check=True,
                       stdout=subprocess.DEVNULL)
    namespace = 'swallow-social-' + uuid.uuid4().hex
    ports = {name: free_port() for name in ('user', 'friend', 'group', 'history', 'interfaces')}
    env = os.environ.copy()
    env.pop('GOROOT', None)
    processes = []
    with isolated_kafka(namespace) as (kafka_container, kafka_address), tempfile.TemporaryDirectory(prefix='swallow-social-') as directory:
        tmp = Path(directory)
        for name in ports:
            subprocess.run(['go', 'build', '-o', str(tmp / name), f'./apps/{name}/cmd'],
                           cwd=ROOT, env=env, check=True)
            cfg = (ROOT / f'configs/{name}.yaml').read_text()
            for old, new in [('port: 6800', f'port: {ports[name]}'),
                             ('port: 6804', f'port: {ports[name]}'),
                             ('port: 6803', f'port: {ports[name]}'),
                             ('port: 6805', f'port: {ports[name]}'),
                             ('port: 8080', f'port: {ports[name]}'),
                             ('127.0.0.1:3306', '127.0.0.1:23306'),
                             ('username: swallow', 'username: root'),
                             ('password: swallow', 'password: swallow-test'),
                             ('/swallow/services', '/' + namespace),
                             ('prefix: "sw:"', f"prefix: '{namespace}:'"),
                             ('127.0.0.1:9092', kafka_address)]:
                cfg = cfg.replace(old, new)
            (tmp / f'{name}.yaml').write_text(cfg)
        topic = namespace + '-group-create'
        subprocess.run(['docker', 'exec', kafka_container, '/opt/kafka/bin/kafka-topics.sh', '--bootstrap-server', 'localhost:9092', '--create', '--if-not-exists', '--topic', topic, '--partitions', '4', '--replication-factor', '1'], check=True, stdout=subprocess.DEVNULL)
        group_cfg = tmp / 'group.yaml'
        group_cfg.write_text(group_cfg.read_text().replace('CHAT_GROUP_MEMBER', topic).replace('group_id: group_member', 'group_id: ' + namespace))
        log = (tmp / 'services.log').open('w+')
        try:
            for name in ports:
                processes.append(subprocess.Popen([str(tmp / name), '-cfg', str(tmp / f'{name}.yaml')],
                                                  cwd=ROOT, env=env, stdout=log, stderr=log))
            base = f'http://127.0.0.1:{ports["interfaces"]}'
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
            gets = {'list', 'detail', 'request_list', 'relation', 'blocked_list', 'search',
                    'member_list', 'member_detail', 'self_detail', 'notice', 'config', 'member_task_status'}
            covered = set()

            def call(path, data=None, token=None, code=0):
                method = 'GET' if path.rsplit('/', 1)[1] in gets else 'POST'
                if data:
                    data = {key: hashlib.md5(value.encode()).hexdigest() if key in ('password', 'old_password') else value for key, value in data.items()}
                body = json.dumps(data or {}).encode()
                headers = {'Content-Type': 'application/json'}
                if token:
                    headers['Authorization'] = 'Bearer ' + token
                url = base + path
                if method == 'GET':
                    url += '?' + urllib.parse.urlencode(data or {})
                    body = None
                req = urllib.request.Request(url, data=body, headers=headers, method=method)
                with opener.open(req, timeout=15) as response:
                    result = json.load(response)
                if code is not None:
                    assert result['code'] == code, (path, data, result, code)
                covered.add(path)
                return result if code is None else result.get('data')

            deadline = time.monotonic() + 35
            while True:
                try:
                    call('/open/user/sign_in', {'account_id': 'readiness', 'password': 'wrong-123',
                                                'device_id': 'ready', 'platform': 1}, code=401)
                    break
                except (OSError, AssertionError):
                    if time.monotonic() > deadline or any(p.poll() is not None for p in processes):
                        raise
                    time.sleep(.2)

            users = []
            for i in range(4):
                phone = f'18{i}{str(time.time_ns())[-10:]}'
                call('/open/user/send_code', {'country_code': '+86', 'phone': phone, 'purpose': 'sign_up'})
                users.append(call('/open/user/sign_up', {'country_code': '+86', 'phone': phone,
                            'code': VERIFICATION_CODE, 'password': 'Password-123', 'device_id': 'device-1',
                            'platform': 1, 'nickname': f'User{i}'}))
            a, b, c, d = users
            ta, tb, tc, td = (u['access_token'] for u in users)
            au, bu, cu, du = (u['uid'] for u in users)
            def sql(statement):
                return subprocess.check_output(COMPOSE + ['exec', '-T', 'mysql', 'mysql', '-uroot',
                                               '-pswallow-test', '-N', '-B', '-e', statement], cwd=ROOT).decode().strip()

            # Existing private conversations are bound without creating a second conversation.
            low, high = sorted([int(au), int(bu)])
            sql(f"INSERT INTO chat.conversation(conv_id,creator_uid,conv_type,private_uid_low,private_uid_high,member_count,member_ver) "
                f"VALUES(100,{au},1,{low},{high},2,1); "
                f"INSERT INTO chat.conversation_member(conv_id,member_uid,member_ver) VALUES(100,{au},1),(100,{bu},1); "
                f"INSERT INTO chat.user_conversation(uid,conv_id,conv_type) VALUES({au},100,1),({bu},100,1)")
            # All public management endpoints must be protected by JWT.
            for area, names in {
                'friend': 'send_request request_list accept_request reject_request delete list detail update_remark relation block unblock blocked_list',
                'group': 'create update detail list search send_request request_list accept_request reject_request add_member remove_member member_list member_detail self_detail update_nickname add_admin remove_admin transfer_ownership mute_member unmute_member mute_all unmute_all notice update_notice config update_config leave dissolve',
            }.items():
                for name in names.split():
                    call(f'/api/{area}/{name}', code=401)
            f = lambda name, data=None, token=ta, code=0: call('/api/friend/' + name, data, token, code)
            def g(name, data=None, token=ta, code=0):
                value = call('/api/group/' + name, data, token, code)
                # Ordinary synchronous scenarios explicitly await their accepted task;
                # concurrency scenarios use code=None and inspect acceptance separately.
                if name == 'add_member' and code == 0:
                    wait_task(data['conv_id'], value['task_id'], token)
                return value
            def wait_task(conv_id, task_id, token=ta):
                if not int(task_id):
                    return {'pending_count':0,'succeeded_count':0,'failed_count':0,'failed_member_uids':[]}
                deadline = time.monotonic() + 90
                while True:
                    progress = g('member_task_status', {'conv_id': conv_id, 'task_id': task_id}, token)
                    if not progress['pending_count']:
                        return progress
                    assert time.monotonic() < deadline, progress
                    time.sleep(.1)

            initial = f('list', {'full': True, 'limit': 1})
            assert not initial['items']
            req = f('send_request', {'target_uid': bu, 'uid': du, 'request_msg': 'hello', 'source': 1})
            assert req['sender_uid'] == au
            assert len(f('request_list', token=tb)['items']) == 1
            assert len(f('request_list', {'sent': True})['items']) == 1
            f('accept_request', {'request_id': req['request_id']}, tc, 3403)
            # Approval races serialize and commit a single pair of list versions.
            with concurrent.futures.ThreadPoolExecutor(max_workers=2) as pool:
                results = list(pool.map(lambda _: f('accept_request', {'request_id': req['request_id']}, tb, None), range(2)))
            assert sorted(r['code'] for r in results) == [0, 3409], results
            assert f('detail', {'target_uid': bu})['friend_uid'] == bu
            assert f('relation', {'target_uid': au}, tb)['is_friend'] is True
            f('update_remark', {'target_uid': bu, 'remark': 'B'})
            assert f('detail', {'target_uid': bu})['remark'] == 'B'
            assert f('detail', {'target_uid': bu})['conv_id'] == '100'
            assert sql(f'SELECT remark FROM chat.user_conversation WHERE uid={au} AND conv_id=100') == 'B'
            full = f('list', {'full': True, 'limit': 1})
            assert len(full['items']) == 1 and not full['has_more']
            f('update_remark', {'target_uid': bu, 'remark': ''})
            delta = f('list', {'state_id': full['state_id'], 'after_ver': full['next_ver'], 'after_id': full['next_id']})
            assert delta['items'][0]['remark'] == ''
            f('block', {'target_uid': bu})
            assert f('relation', {'target_uid': bu})['blocked'] is True
            assert f('blocked_list')['items'][0]['blocked_uid'] == bu
            f('delete', {'target_uid': bu})
            assert f('relation', {'target_uid': bu})['is_friend'] is False
            assert f('relation', {'target_uid': au}, tb)['is_friend'] is True
            assert f('relation', {'target_uid': bu})['blocked'] is True
            f('send_request', {'target_uid': bu}, code=3403)
            f('unblock', {'target_uid': bu})
            req = f('send_request', {'target_uid': bu})
            f('reject_request', {'request_id': req['request_id']}, tb)
            # Direct add and denied policy, restoration preserves original relationship row/remark.
            call('/api/user/update_config', {'friend_policy': 2}, tb)
            f('send_request', {'target_uid': bu}, code=3403)
            call('/api/user/update_config', {'friend_policy': 0}, tb)
            assert f('send_request', {'target_uid': bu})['status'] == 1
            assert f('relation', {'target_uid': bu})['is_friend'] is True
            # Concurrent duplicate requests must share one pending row.
            with concurrent.futures.ThreadPoolExecutor(max_workers=4) as pool:
                pending = list(pool.map(lambda _: f('send_request', {'target_uid': cu}), range(4)))
            assert len({r['request_id'] for r in pending}) == 1
            f('accept_request', {'request_id': pending[0]['request_id']}, tc)
            first = f('list', {'full': True, 'limit': 1})
            assert first['has_more'] is True
            continuation = {'full': True, 'limit': 1, 'state_id': first['state_id'],
                            'expected_ver': first['ver'], 'after_ver': first['next_ver'], 'after_id': first['next_id']}
            assert len(f('list', continuation)['items']) == 1
            f('update_remark', {'target_uid': bu, 'remark': 'page changed'})
            # A different page key cannot bypass the fixed-watermark check.
            continuation['limit'] = 2
            f('list', continuation, code=3410)
            f('list', {'state_id': '1', 'after_ver': '0'}, code=3410)
            # Expiration releases the pending unique slot before allowing a new request.
            expiring = f('send_request', {'target_uid': du})
            sql(f"UPDATE chat.friend_request SET expires_ts=1 WHERE request_id={expiring['request_id']}")
            replacement = f('send_request', {'target_uid': du})
            assert replacement['request_id'] != expiring['request_id']
            assert sql(f"SELECT status FROM chat.friend_request WHERE request_id={expiring['request_id']}") == '4'
            # Group APIs.
            def wait_creation(conv_id):
                deadline = time.monotonic() + 90
                while True:
                    progress = g('member_task_status', {'conv_id': conv_id})
                    if progress['pending_count'] == 0:
                        return progress
                    assert time.monotonic() < deadline, ('creation did not finish', progress)
                    time.sleep(.1)
            creation = g('create', {'conv_name': 'Social integration', 'member_uids': [int(bu)], 'about': 'initial'})
            group = creation['conversation']
            assert creation['queued_member_count'] == 1
            assert wait_creation(group['conv_id'])['failed_count'] == 0

            gid = group['conv_id']
            q = lambda **kw: dict(conv_id=gid, **kw)
            assert g('detail', q())['member_count'] == 2
            g('detail', q(), tc, 4403)
            g('update', q(conv_name='Social renamed', avatar='', about=''))
            assert g('detail', q())['about'] == ''
            assert len(g('member_list', q())['items']) == 2
            assert g('member_detail', q(target_uid=bu))['role'] == 0
            assert g('self_detail', q(), tb)['member_uid'] == bu
            g('update_nickname', q(nickname='Bee'), tb)
            assert g('self_detail', q(), tb)['alias'] == 'Bee'
            cfg = g('config', q())
            assert cfg['join_policy'] == 1
            g('update_config', q(search_enabled=True, member_limit=3))
            assert g('search', {'keyword': 'Social renamed'})['items'][0]['conv_id'] == gid
            assert g('notice', q())['ver'] == '0'
            notice = g('update_notice', q(content='Welcome', expected_ver='0'))
            assert notice['ver'] == '1'
            g('update_notice', q(content='stale', expected_ver='0'), code=4409)
            assert g('notice', q())['content'] == 'Welcome'
            g('add_admin', q(target_uid=bu, admin_rights=12))
            g('update', q(about='by admin'), tb)
            g('mute_member', q(target_uid=au), tb, 4403)
            g('remove_admin', q(target_uid=bu))
            g('update', q(about='forbidden'), tb, 4403)
            g('mute_member', q(target_uid=bu, until_ts=0))
            assert int(g('member_detail', q(target_uid=bu))['banned_rights']) & 3 == 3
            g('unmute_member', q(target_uid=bu))
            assert int(g('member_detail', q(target_uid=bu))['banned_rights']) & 3 == 0
            g('mute_all', q())
            assert int(g('detail', q())['permissions']) & 3 == 3
            g('unmute_all', q())
            assert int(g('detail', q())['permissions']) & 3 == 0
            application = g('send_request', q(request_msg='join'), tc)
            assert g('request_list', q())['items'][0]['request_id'] == application['request_id']
            g('reject_request', q(request_id=application['request_id']))
            application = g('send_request', q(), tc)
            sql(f'INSERT INTO message.message_commit_head(conv_id,msg_seq) VALUES({gid},42)')
            g('accept_request', q(request_id=application['request_id']))
            assert g('self_detail', q(), tc)['min_visible_seq'] == '43'
            assert g('detail', q())['member_count'] == 3
            # Limit failure must roll back every member and list projection.
            limited_task = g('add_member', q(member_uids=[int(du)]))
            assert wait_task(gid, limited_task['task_id'])['failed_count'] == 1
            g('update_config', q(member_limit=5, join_policy=0, invite_policy=1, history_visible=True))
            g('add_member', q(member_uids=[int(du)]), tb)
            assert len(g('member_list', q())['items']) == 4
            before = g('list', {'full': True}, tc)
            assert len(before['items']) == 1 and before['groups'][0]['conv_id'] == gid
            g('remove_member', q(target_uid=cu))
            g('detail', q(), tc, 4403)  # Cached data cannot bypass live membership.
            delta = g('list', {'state_id': before['state_id'], 'after_ver': before['next_ver'], 'after_id': before['next_id']}, tc)
            assert int(delta['items'][0]['removed_ts']) > 0
            g('transfer_ownership', q(target_uid=bu))
            g('dissolve', q(), code=4403)
            g('leave', q())
            g('leave', q(), tb, 4409)
            g('dissolve', q(), tb)
            assert not g('list', {'full': True}, tb)['items']
            # Only disposable fixture accounts in the guarded tmpfs database.
            invited = list(range(1000000, 1010000))
            for start in range(0, len(invited), 500):
                rows = ','.join(f'({uid})' for uid in invited[start:start + 500])
                sql('INSERT INTO chat.user_account(uid) VALUES' + rows)
            from group_concurrency import run_group_concurrency
            run_group_concurrency(g, sql, invited)
            if os.environ.get('GROUP_CONCURRENCY_ONLY') == '1':
                return
            before_count = int(sql('SELECT COUNT(*) FROM chat.conversation'))
            for members in (invited + [1010000], invited[:-1] + [invited[0]]):
                result = g('create', {'conv_name': 'Invalid large group', 'member_uids': members}, code=None)
                assert result['code'] != 0, result
            assert int(sql('SELECT COUNT(*) FROM chat.conversation')) == before_count
            # Hold publishing, not HTTP, to prove response does not wait for any invited member.
            sql("CREATE TRIGGER chat.delay_group_tasks BEFORE INSERT ON chat.group_member_batch FOR EACH ROW SET NEW.available_ts=9999999999999")
            try:
                started = time.monotonic()
                result = g('create', {'conv_name': 'QA asynchronous ten thousand', 'member_uids': invited})
                elapsed = time.monotonic() - started
            finally:
                sql('DROP TRIGGER chat.delay_group_tasks')
            large_id = result['conversation']['conv_id']
            assert result['queued_member_count'] == 10000
            assert result['conversation']['member_count'] == 1
            assert g('member_task_status', {'conv_id': large_id})['pending_count'] == 10000
            assert int(sql(f'SELECT COUNT(*) FROM chat.conversation_member WHERE conv_id={large_id}')) == 1
            # Restart the group process with durable intent still pending.
            index = list(ports).index('group')
            processes[index].send_signal(signal.SIGTERM)
            processes[index].wait(timeout=15)
            processes[index] = subprocess.Popen([str(tmp / 'group'), '-cfg', str(tmp / 'group.yaml')], cwd=ROOT, env=env, stdout=log, stderr=log)
            time.sleep(2)
            sql(f'UPDATE chat.group_member_batch SET available_ts=0 WHERE conv_id={large_id}')
            progress = wait_creation(large_id)
            assert progress['succeeded_count'] == 10000 and progress['failed_count'] == 0, progress
            assert g('detail', {'conv_id': large_id})['member_count'] == 10001
            assert int(sql(f'SELECT COUNT(*) FROM chat.conversation_member WHERE conv_id={large_id} AND member_status=0')) == 10001
            assert int(sql(f'SELECT COUNT(*) FROM chat.user_conversation WHERE conv_id={large_id} AND removed_ts=0 AND state_ver=1')) == 10001
            assert int(sql(f'SELECT COUNT(*) FROM chat.user_conversation p JOIN chat.user_list_state s ON p.uid=s.uid AND s.list_type=2 WHERE p.conv_id={large_id} AND p.group_ver=s.ver')) == 10001
            assert g('member_detail', {'conv_id': large_id, 'target_uid': str(invited[-1])})['member_uid'] == str(invited[-1])
            # Re-publish completed IDs through real Kafka; versions and membership must not change.
            duplicate_ids = sql(f'SELECT batch_id FROM chat.group_member_batch WHERE conv_id={large_id} ORDER BY batch_id')
            versions = sql('SELECT SUM(ver) FROM chat.user_list_state')
            subprocess.run(['docker', 'exec', '-i', kafka_container, '/opt/kafka/bin/kafka-console-producer.sh', '--bootstrap-server', 'localhost:9092', '--topic', topic], input=(duplicate_ids + '\n').encode(), check=True, stdout=subprocess.DEVNULL)
            time.sleep(1)
            assert sql('SELECT SUM(ver) FROM chat.user_list_state') == versions
            assert g('detail', {'conv_id': large_id})['member_count'] == 10001
            prior_failed_versions = sql('SELECT uid,ver FROM chat.user_list_state WHERE uid BETWEEN 1000000 AND 1000499 AND list_type=2 ORDER BY uid')
            # A late write failure rolls back only the first 500-member batch; later batches succeed.
            sql("CREATE TRIGGER chat.reject_initial_batch BEFORE INSERT ON chat.conversation_sync_pending FOR EACH ROW SET NEW.uid=IF(NEW.uid BETWEEN 1000000 AND 1000499,NULL,NEW.uid)")
            try:
                partial = g('create', {'conv_name': 'QA failed batch continues', 'member_uids': invited})['conversation']
                progress = wait_creation(partial['conv_id'])
            finally:
                sql('DROP TRIGGER chat.reject_initial_batch')
            assert progress['failed_count'] == 500 and progress['succeeded_count'] == 9500, progress
            assert set(progress['failed_member_uids']) == set(invited[:500])
            assert g('detail', {'conv_id': partial['conv_id']})['member_count'] == 9501
            assert int(sql(f"SELECT COUNT(*) FROM chat.conversation_member WHERE conv_id={partial['conv_id']} AND member_uid BETWEEN 1000000 AND 1000499")) == 0
            assert sql('SELECT uid,ver FROM chat.user_list_state WHERE uid BETWEEN 1000000 AND 1000499 AND list_type=2 ORDER BY uid') == prior_failed_versions
            assert int(sql(f"SELECT COUNT(*) FROM chat.user_conversation p JOIN chat.user_list_state s ON p.uid=s.uid AND s.list_type=2 WHERE p.conv_id={partial['conv_id']} AND p.group_ver=s.ver")) == 9501
            # Unknown users fail their batch and do not block later valid targets.
            missing = g('create', {'conv_name': 'QA missing batch continues', 'member_uids': [999999999] + invited[:999]})['conversation']
            progress = wait_creation(missing['conv_id'])
            assert progress['failed_count'] == 500 and progress['succeeded_count'] == 500, progress
            # Nonowners cannot read failed target IDs.
            g('member_task_status', {'conv_id': large_id}, tb, code=4403)
            # add_member accepts ten thousand targets independently of worker progress.
            add_group = g('create', {'conv_name': 'QA asynchronous add ten thousand'})['conversation']['conv_id']
            sql("CREATE TRIGGER chat.delay_add_tasks BEFORE INSERT ON chat.group_member_batch FOR EACH ROW SET NEW.available_ts=9999999999999")
            try:
                started_add = time.monotonic()
                accepted = g('add_member', {'conv_id': add_group, 'member_uids': invited}, code=None)
                add_elapsed = time.monotonic() - started_add
            finally:
                sql('DROP TRIGGER chat.delay_add_tasks')
            assert accepted['code'] == 0 and accepted['data']['queued_member_count'] == 10000
            assert g('detail', {'conv_id': add_group})['member_count'] == 1
            sql(f'INSERT INTO message.message_commit_head(conv_id,msg_seq) VALUES({add_group},42)')
            sql("CREATE TRIGGER chat.reject_add_batch BEFORE INSERT ON chat.conversation_sync_pending FOR EACH ROW SET NEW.uid=IF(NEW.uid BETWEEN 1000000 AND 1000499,NULL,NEW.uid)")
            try:
                sql(f'UPDATE chat.group_member_batch SET available_ts=0 WHERE conv_id={add_group}')
                progress = wait_task(add_group, accepted['data']['task_id'])
            finally:
                sql('DROP TRIGGER chat.reject_add_batch')
            assert progress['succeeded_count'] == 9500 and progress['failed_count'] == 500, progress
            assert g('detail', {'conv_id': add_group})['member_count'] == 9501
            assert g('member_detail', {'conv_id': add_group, 'target_uid': str(invited[-1])})['min_visible_seq'] == '43'
            version_before_retry = int(sql('SELECT SUM(ver) FROM chat.user_list_state'))
            retry = g('add_member', {'conv_id': add_group, 'member_uids': invited})
            assert retry['queued_member_count'] == 10000
            assert wait_task(add_group, retry['task_id'])['failed_count'] == 0
            assert g('detail', {'conv_id': add_group})['member_count'] == 10001
            assert int(sql('SELECT SUM(ver) FROM chat.user_list_state')) == version_before_retry + 500
            task_count = sql(f'SELECT COUNT(*) FROM chat.group_member_batch WHERE conv_id={add_group}')
            version_before_noop = sql('SELECT SUM(ver) FROM chat.user_list_state')
            group_version_before_noop = sql(f'SELECT member_ver FROM chat.conversation WHERE conv_id={add_group}')
            # Existing active memberships are removed before account validation too.
            sql(f'UPDATE chat.user_account SET user_status=1 WHERE uid={invited[0]}')
            try:
                noop = g('add_member', {'conv_id':add_group,'member_uids':invited})
                assert noop['queued_member_count']==10000
                assert wait_task(add_group,noop['task_id'])['failed_count']==0
            finally:
                sql(f'UPDATE chat.user_account SET user_status=0 WHERE uid={invited[0]}')
            assert int(sql(f'SELECT COUNT(*) FROM chat.group_member_batch WHERE conv_id={add_group}'))==int(task_count)+20
            assert sql('SELECT SUM(ver) FROM chat.user_list_state') == version_before_noop
            assert sql(f'SELECT member_ver FROM chat.conversation WHERE conv_id={add_group}') == group_version_before_noop
            assert g('detail',{'conv_id':add_group})['member_count']==10001
            print(f'PASS: add_member asynchronously accepted 10000 in {add_elapsed:.3f}s; 500 failed then 9500 succeeded; retry deduplicates; live history boundary')
            print(f'PASS: asynchronous 10000 invited + owner; HTTP {elapsed:.3f}s before dispatch; MQ duplicate/restart recovery; 500 failed + 9500 succeeded; batch rollback and progress authorization')
            # Durable second deletion eventually drains, and fresh reads still reflect committed data.
            time.sleep(1.6)
            assert f('relation', {'target_uid': bu})['is_friend'] is True
            print(f'PASS: {len(covered)} endpoints; JWT/identity, approval races, policies, roles, zero updates, sync tombstones, live cache authorization')
        except Exception:
            log.flush();log.seek(0)
            print(log.read()[-6000:])
            raise
        finally:
            for process in reversed(processes):
                if process.poll() is None:
                    process.send_signal(signal.SIGTERM)
            for process in reversed(processes):
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill();process.wait()
            log.close()
            # Remove only this test's Redis keys; never flush a shared instance.
            keys = subprocess.check_output(['redis-cli', '--scan', '--pattern', namespace + ':*']).decode().splitlines()
            for start in range(0, len(keys), 100):
                subprocess.run(['redis-cli', 'UNLINK', *keys[start:start+100]], stdout=subprocess.DEVNULL, check=True)


if __name__ == '__main__':
    run()
