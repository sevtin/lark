#!/usr/bin/env python3
"""Exercise a persistent 10000-member group on the guarded swallow-dev database."""

import hashlib
import json
import subprocess
import time
import urllib.parse
import urllib.request
import uuid

BASE = 'http://127.0.0.1:8080'
PASSWORD = hashlib.md5(b'12345678').hexdigest()
GROUP_SIZE = 10000
SEED_USER_COUNT = 100001
TASK_TIMEOUT_SECONDS = 300
MESSAGE_TIMEOUT_SECONDS = 30
GET_ENDPOINTS = {
    'detail', 'list', 'search', 'request_list', 'member_list', 'member_detail',
    'self_detail', 'notice', 'config', 'member_task_status',
}


def sql(statement):
    result = subprocess.run(
        ['docker', 'exec', 'swallow-dev-mysql-1', 'sh', '-c',
         'MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql -uroot -N -B -e "$1"',
         'sql', statement], check=True, capture_output=True, text=True,
    )
    return result.stdout.strip()


def call(path, payload=None, token=None, expected=0, method='POST'):
    url = BASE + path
    if method == 'GET':
        url += '?' + urllib.parse.urlencode(payload or {})
    request = urllib.request.Request(
        url,
        data=None if method == 'GET' else json.dumps(payload or {}).encode(),
        headers={
            'Content-Type': 'application/json',
            **({'Authorization': 'Bearer ' + token} if token else {}),
        },
        method=method,
    )
    with urllib.request.urlopen(request, timeout=30) as response:
        result = json.load(response)
    if result['code'] != expected:
        raise AssertionError((path, payload, result, expected))
    return result.get('data')


def group(name, payload=None, token=None, expected=0):
    return call('/api/group/' + name, payload, token, expected,
                'GET' if name in GET_ENDPOINTS else 'POST')


def login(number):
    data = call('/open/user/sign_in', {
        'account_id': f'dev{number:05d}', 'password': PASSWORD,
        'device_id': 'large-group-qa-' + str(number), 'platform': 5,
    })
    return data['uid'], data['access_token']


def wait_task(conv_id, task_id, token):
    deadline = time.monotonic() + TASK_TIMEOUT_SECONDS
    while time.monotonic() < deadline:
        data = group('member_task_status', {'conv_id': conv_id, 'task_id': task_id}, token)
        if data['pending_count'] == 0:
            return data
        time.sleep(.25)
    raise TimeoutError('group member task did not finish')


def main():
    project = subprocess.check_output(
        ['docker', 'inspect', '-f', '{{ index .Config.Labels "com.docker.compose.project" }}',
         'swallow-dev-mysql-1'], text=True,
    ).strip()
    if project != 'swallow-dev' or sql('SELECT COUNT(*) FROM chat.user_account') != str(SEED_USER_COUNT):
        raise RuntimeError('Expected the dedicated, freshly seeded swallow-dev database')

    owner, owner_token = login(1)
    admin, admin_token = login(2)
    member, member_token = login(3)
    removable, removable_token = login(4)
    outsider, outsider_token = login(SEED_USER_COUNT)
    invited = [int(uid) for uid in sql(
        'SELECT uid FROM chat.user_account WHERE phone BETWEEN 13000000002 AND 13000010000 ORDER BY phone'
    ).splitlines()]
    assert len(invited) == GROUP_SIZE - 1
    assert [admin, member, removable] == [str(uid) for uid in invited[:3]]

    created = group('create', {
        'conv_name': '万人群功能验证', 'about': '100001 user QA', 'member_uids': invited,
    }, owner_token)
    conv_id = created['conversation']['conv_id']
    assert created['queued_member_count'] == GROUP_SIZE - 1
    progress = wait_task(conv_id, created['task_id'], owner_token)
    assert progress['succeeded_count'] == GROUP_SIZE - 1 and progress['failed_count'] == 0, progress
    assert group('detail', {'conv_id': conv_id}, owner_token)['member_count'] == GROUP_SIZE
    assert sql(f'SELECT COUNT(*) FROM chat.conversation_member WHERE conv_id={conv_id} AND member_status=0') == str(GROUP_SIZE)
    assert sql(f'SELECT COUNT(*) FROM chat.user_conversation WHERE conv_id={conv_id} AND removed_ts=0') == str(GROUP_SIZE)
    print('PASS: 10000 members committed with matching relation and personal projections')

    ctx = {'conv_id': conv_id, 'conv_type': 2}
    assert group('member_list', {'conv_id': conv_id, 'limit': 200}, owner_token)['has_more']
    assert group('member_detail', {'conv_id': conv_id, 'target_uid': member}, owner_token)['member_uid'] == member
    assert group('self_detail', {'conv_id': conv_id}, member_token)['member_uid'] == member
    group('detail', {'conv_id': conv_id}, outsider_token, 4403)
    group('update', {'conv_id': conv_id, 'about': 'denied'}, member_token, 4403)
    group('update_config', {'conv_id': conv_id, 'search_enabled': True}, member_token, 4403)
    group('add_admin', {'conv_id': conv_id, 'target_uid': admin, 'admin_rights': 63}, owner_token)
    group('update', {'conv_id': conv_id, 'about': 'admin updated'}, admin_token)
    assert group('detail', {'conv_id': conv_id}, member_token)['about'] == 'admin updated'
    group('update_nickname', {'conv_id': conv_id, 'nickname': 'member QA'}, member_token)
    assert group('self_detail', {'conv_id': conv_id}, member_token)['alias'] == 'member QA'
    group('update_config', {'conv_id': conv_id, 'search_enabled': True}, owner_token)
    assert any(item['conv_id'] == conv_id for item in group('search', {'keyword': '万人群功能验证'}, outsider_token)['items'])
    version = group('notice', {'conv_id': conv_id}, owner_token)['ver']
    notice = group('update_notice', {'conv_id': conv_id, 'content': '万人群公告', 'expected_ver': version}, admin_token)
    group('update_notice', {'conv_id': conv_id, 'content': 'stale', 'expected_ver': version}, admin_token, 4409)
    assert notice['ver'] != version
    print('PASS: owner/admin/member/outsider group permissions, search, profile and notice CAS')

    epoch = call('/api/conversation/sync', token=owner_token, method='GET')['server_epoch']
    def send(sender_token, content, visible_uids=None, expected=0):
        request_id = str(uuid.uuid4())
        payload = {**ctx, 'cli_msg_id': request_id, 'msg_type': 1,
                   'body': json.dumps({'content': content}), 'expected_server_epoch': epoch}
        if visible_uids is not None:
            payload['visible_uids'] = [int(uid) for uid in visible_uids]
        call('/api/msg/send', payload, sender_token, expected)
        return request_id

    def history(token):
        return call('/api/history/list', ctx, token, method='GET')['items']

    def wait_message(token, request_id):
        deadline = time.monotonic() + MESSAGE_TIMEOUT_SECONDS
        while time.monotonic() < deadline:
            for item in history(token):
                if item.get('cli_msg_id') == request_id:
                    return item
            time.sleep(.2)
        raise TimeoutError('message not committed or visible: ' + request_id)

    public_id = send(member_token, '万人群公开消息')
    public = wait_message(owner_token, public_id)
    assert any(item.get('cli_msg_id') == public_id for item in history(removable_token))
    group('mute_member', {'conv_id': conv_id, 'target_uid': member, 'until_ts': 0}, admin_token)
    send(member_token, '禁言期间消息', expected=2703)
    group('unmute_member', {'conv_id': conv_id, 'target_uid': member}, admin_token)
    group('mute_all', {'conv_id': conv_id}, owner_token)
    send(member_token, '全员禁言期间消息', expected=2703)
    admin_id = send(admin_token, '管理员禁言豁免')
    wait_message(owner_token, admin_id)
    group('unmute_all', {'conv_id': conv_id}, owner_token)
    secret_id = send(owner_token, '仅管理员可见', [admin])
    secret = wait_message(admin_token, secret_id)
    assert not any(item.get('cli_msg_id') == secret_id for item in history(member_token))
    assert not any(item.get('cli_msg_id') == secret_id for item in history(removable_token))
    call('/api/history/list', ctx, outsider_token, 2703, 'GET')
    assert sql(f'SELECT COUNT(*) FROM message.message WHERE conv_id={conv_id} AND cli_msg_id IN ("{public_id}","{admin_id}","{secret_id}")') == '3'
    assert int(secret['msg_seq']) > int(public['msg_seq'])
    print('PASS: real group messages, mute rules, selected visibility and exact persisted identities')

    group('remove_member', {'conv_id': conv_id, 'target_uid': removable}, admin_token)
    group('detail', {'conv_id': conv_id}, removable_token, 4403)
    call('/api/history/list', ctx, removable_token, 2703, 'GET')
    added = group('add_member', {'conv_id': conv_id, 'member_uids': [int(removable)]}, owner_token)
    assert wait_task(conv_id, added['task_id'], owner_token)['failed_count'] == 0
    assert group('detail', {'conv_id': conv_id}, owner_token)['member_count'] == GROUP_SIZE
    application = group('send_request', {'conv_id': conv_id, 'request_msg': 'QA join'}, outsider_token)
    assert group('request_list', {'conv_id': conv_id}, owner_token)['items'][0]['request_id'] == application['request_id']
    group('reject_request', {'conv_id': conv_id, 'request_id': application['request_id']}, admin_token)
    application = group('send_request', {'conv_id': conv_id}, outsider_token)
    group('accept_request', {'conv_id': conv_id, 'request_id': application['request_id']}, owner_token)
    assert group('detail', {'conv_id': conv_id}, owner_token)['member_count'] == GROUP_SIZE + 1
    group('leave', {'conv_id': conv_id}, outsider_token)
    assert group('detail', {'conv_id': conv_id}, owner_token)['member_count'] == GROUP_SIZE
    group('transfer_ownership', {'conv_id': conv_id, 'target_uid': admin}, owner_token)
    group('dissolve', {'conv_id': conv_id}, owner_token, 4403)
    group('transfer_ownership', {'conv_id': conv_id, 'target_uid': owner}, admin_token)
    group('remove_admin', {'conv_id': conv_id, 'target_uid': admin}, owner_token)
    assert group('detail', {'conv_id': conv_id}, owner_token)['member_count'] == GROUP_SIZE
    print('PASS: remove/reinvite, request reject/accept, leave, ownership and final 10000 members')
    print('GROUP_ID=' + conv_id)


if __name__ == '__main__':
    main()
