"""Concurrency scenarios for the isolated real HTTP/MySQL/Kafka social harness."""
import concurrent.futures
import threading
import time


def run_group_concurrency(g, sql, invited):
    def parallel(jobs):
        gate = threading.Barrier(len(jobs))
        def execute(job):
            gate.wait(timeout=15)
            return job()
        with concurrent.futures.ThreadPoolExecutor(max_workers=len(jobs)) as pool:
            return list(pool.map(execute, jobs))

    creation_tasks = {}
    def create(name, members=()):
        result = g('create', {'conv_name': name, 'member_uids': list(members)})
        conv_id = result['conversation']['conv_id']
        creation_tasks[conv_id] = result['task_id']
        return conv_id

    def quiet(conv_id, task_id=None):
        deadline = time.monotonic() + 60
        while True:
            progress = g('member_task_status', {'conv_id': conv_id, **({'task_id': task_id} if task_id else {})})
            if not progress['pending_count']:
                return progress
            assert time.monotonic() < deadline, progress
            time.sleep(.1)


    def assert_consistent(conv_id, expected=None):
        values = [int(v) for v in sql(f'''SELECT c.member_count,
          (SELECT COUNT(*) FROM chat.conversation_member m WHERE m.conv_id=c.conv_id AND m.member_status=0),
          (SELECT COUNT(*) FROM chat.user_conversation p WHERE p.conv_id=c.conv_id AND p.member_status=0 AND p.removed_ts=0)
          FROM chat.conversation c WHERE c.conv_id={conv_id}''').split('\t')]
        assert values[0] == values[1] == values[2], ('inconsistent membership', values)
        if expected is not None:
            assert values[0] == expected, (values, expected)
        assert int(sql(f'''SELECT COUNT(*) FROM chat.user_conversation p
          JOIN chat.conversation_member m ON m.conv_id=p.conv_id AND m.member_uid=p.uid
          WHERE p.conv_id={conv_id} AND (p.member_status<>m.member_status OR p.min_visible_seq<>m.min_visible_seq OR p.clear_seq<>m.clear_seq)''')) == 0

    # Distinct create commands from one owner serialize that owner's list version.
    created = parallel([lambda: create('QA concurrent create') for _ in range(16)])
    assert len(set(created)) == 16
    ids = ','.join(created)
    assert int(sql(f'SELECT COUNT(DISTINCT group_ver) FROM chat.user_conversation WHERE conv_id IN ({ids})')) == 16

    conv_id = created[0]
    target = invited[0]
    results = parallel([lambda: g('add_member', {'conv_id': conv_id, 'member_uids': [target]}, code=None) for _ in range(24)])
    assert all(r['code'] == 0 for r in results), results
    quiet(conv_id)
    assert_consistent(conv_id, 2)
    assert sql(f'SELECT member_ver FROM chat.conversation WHERE conv_id={conv_id}') == '2'
    results = parallel([lambda: g('remove_member', {'conv_id': conv_id, 'target_uid': str(target)}, code=None) for _ in range(24)])
    assert sum(r['code'] == 0 for r in results) == 1, results
    assert all(r['code'] in (0, 4404) for r in results), results
    assert_consistent(conv_id, 1)
    assert sql(f'SELECT member_ver FROM chat.conversation WHERE conv_id={conv_id}') == '3'

    # Overlapping batches, deliberately reversed, must not duplicate membership.
    results = parallel([lambda i=i: g('add_member', {'conv_id': conv_id, 'member_uids': list(reversed(invited[i:i+8]))}, code=None) for i in range(16)])
    assert all(r['code'] == 0 for r in results), results
    quiet(conv_id)
    assert_consistent(conv_id, 24)
    for _ in range(3):
        results = parallel([
            (lambda: g('add_member', {'conv_id': conv_id, 'member_uids': [target]}, code=None)) if i % 2 else
            (lambda: g('remove_member', {'conv_id': conv_id, 'target_uid': str(target)}, code=None))
            for i in range(24)])
        assert all(r['code'] in (0, 4404) for r in results), results
        quiet(conv_id)
        assert_consistent(conv_id)

    # Overlapping users across different groups must also follow one global lock order.
    high = [3000000000000000000 + i for i in range(10)]
    sql('INSERT INTO chat.user_account(uid) VALUES' + ','.join(f'({uid})' for uid in high))
    across = invited[:10] + high
    for _ in range(3):
        groups = parallel([lambda: create('QA cross-group overlapping users') for _ in range(8)])
        accepted = parallel([lambda gid=gid: g('add_member', {'conv_id':gid, 'member_uids':across}, code=None) for gid in groups])
        assert all(r['code']==0 for r in accepted), accepted
        for gid in groups:
            progress=quiet(gid)
            assert progress['failed_count']==0, ('cross-group overlap',gid,progress)
            assert_consistent(gid,21)

    # Capacity checks and increment happen under the same group lock.
    capacity = created[1]
    g('update_config', {'conv_id': capacity, 'member_limit': 2, 'history_visible': True})
    results = parallel([lambda uid=uid: g('add_member', {'conv_id': capacity, 'member_uids': [uid]}, code=None) for uid in invited[:24]])
    assert all(r['code'] == 0 for r in results), results
    progress=quiet(capacity)
    assert progress['succeeded_count']==1 and progress['failed_count']==23,progress
    assert_consistent(capacity, 2)

    # A newer explicit removal must not invalidate unrelated queued invitations.
    sql("CREATE TRIGGER chat.delay_concurrent_create BEFORE INSERT ON chat.group_member_batch FOR EACH ROW SET NEW.available_ts=9999999999999")
    try:
        pending = create('QA delayed create and explicit removal', invited[:20])
    finally:
        sql('DROP TRIGGER chat.delay_concurrent_create')
    g('add_member', {'conv_id': pending, 'member_uids': [target]})
    g('remove_member', {'conv_id': pending, 'target_uid': str(target)})
    sql(f'UPDATE chat.group_member_batch SET available_ts=0 WHERE conv_id={pending}')
    progress=quiet(pending,creation_tasks[pending])
    assert progress['succeeded_count'] == 19 and progress['failed_count'] == 1, progress
    assert progress['failed_member_uids'] == [target], progress
    assert_consistent(pending, 20)
    # A fresh request made after removal may rejoin, preserving visibility and preferences.
    sql(f"UPDATE chat.conversation_member SET min_visible_seq=13,clear_seq=7 WHERE conv_id={pending} AND member_uid={target}")
    sql(f"UPDATE chat.user_conversation SET min_visible_seq=13,clear_seq=7,remark='keep',pinned_order=9 WHERE conv_id={pending} AND uid={target}")
    g('add_member', {'conv_id': pending, 'member_uids': [target]})
    assert_consistent(pending, 21)
    assert sql(f'SELECT min_visible_seq,clear_seq,remark,pinned_order FROM chat.user_conversation WHERE conv_id={pending} AND uid={target}')=='13\t7\tkeep\t9'

    print('PASS: concurrent create/add/remove; duplicate, overlapping, mixed commands and capacity; delayed create respects newer removal')
