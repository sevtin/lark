"""Friend and group row-ver sync contracts on isolated MySQL."""
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

from mysql_test_support import MysqlTestCase

CURRENT = Path(__file__).resolve().parents[1]
DDL = 'schema_user_list.sql'


class UserListSyncTest(MysqlTestCase):
    def setUp(self):
        self.sql('DROP DATABASE IF EXISTS chat;', use_db=False)
        for name in ('schema_conversation.sql',
                     'schema_friend.sql',
                     'schema_group.sql', DDL):
            self.sql((CURRENT / name).read_text(), use_db=False)
        examples = (CURRENT / 'examples/user_list_sync.sql').read_text()
        names = ('FRIEND_UPSERT', 'FRIEND_DELETE', 'FRIEND_DELTA_PAGE', 'DELTA_PAGE',
                 'GROUP_LIST_UPDATE', 'PRIVATE_REMARK_INIT', 'FRIEND_FULL_PAGE', 'GROUP_FULL_PAGE', 'FRIEND_TOMBSTONE_CLEANUP', 'LOG_CLEANUP')
        self.blocks = {name: examples.split('-- BEGIN ' + name + '\n')[1].split('-- END ' + name)[0]
                       for name in names}

    def query(self, text, **kwargs):
        return self.sql('USE chat;\n' + text, **kwargs)

    def state(self, uid=1, kind=1):
        self.query(f"INSERT INTO user_list_state (state_id,uid,list_type) "
                   f"VALUES ({1000 + uid * 10 + kind},{uid},{kind});")

    def upsert(self, target, uid=1, remark='remark'):
        self.query(f"SET @uid={uid},@friend_uid={target},@state_id={1000 + uid * 10 + 1},"
                   f"@relation_id={200000 + uid * 1000 + target},@remark='{remark}',@now_ts=1000;"
                   + self.blocks['FRIEND_UPSERT'])

    def delete(self, target):
        self.query(f'SET @uid=1,@friend_uid={target},@now_ts=1000;'
                   + self.blocks['FRIEND_DELETE'])

    def delta(self, after, until):
        return self.query(f'SET @uid=1,@state_id=1011,@after={after},@until={until};'
                          + self.blocks['FRIEND_DELTA_PAGE'])

    def test_parallel_writers_have_ordered_versions_without_friend_logs(self):
        with ThreadPoolExecutor(max_workers=4) as pool:
            list(pool.map(lambda n: self.upsert(n + 10), range(16)))
        self.assertEqual(self.query('SELECT ver FROM user_list_state;'), [['16']])
        self.assertEqual(self.query('SELECT ver FROM friend ORDER BY ver;'),
                         [[str(n)] for n in range(1, 17)])
        self.assertEqual(self.query('SELECT COUNT(*) FROM user_list_change;'), [['0']])

    def test_uncommitted_writer_cannot_be_skipped_by_another_writer(self):
        self.state()
        self.state(uid=2)
        writer = self.session()
        writer.execute("""USE chat; START TRANSACTION;
          SELECT ver FROM user_list_state WHERE uid=1 AND list_type=1 FOR UPDATE;
          UPDATE user_list_state SET ver=1 WHERE uid=1 AND list_type=1;
          INSERT INTO friend (relation_id,uid,friend_uid,ver) VALUES (10,1,20,1);""")
        self.assertEqual(self.query('SELECT ver FROM user_list_state WHERE uid=1;'), [['0']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM friend;'), [['0']])
        self.query("""START TRANSACTION; SELECT state_id FROM user_list_state
          WHERE uid=1 AND list_type=1 FOR UPDATE NOWAIT;""", error=3572)
        self.query("""START TRANSACTION; SELECT state_id FROM user_list_state
          WHERE uid=2 AND list_type=1 FOR UPDATE NOWAIT; COMMIT;""")
        writer.execute('ROLLBACK;')
        self.upsert(20)
        self.assertEqual(self.query('SELECT ver FROM friend;'), [['1']])

    def test_relation_failure_rolls_back_ver(self):
        self.upsert(20)
        self.query("SET @uid=1,@friend_uid=30,@state_id=1011,@relation_id=201030,"
                   "@remark=NULL,@now_ts=1000;" + self.blocks['FRIEND_UPSERT'], error=1048)
        self.assertEqual(self.query('SELECT friend_uid,ver FROM friend;'), [['20','1']])
        self.assertEqual(self.query('SELECT ver FROM user_list_state;'), [['1']])

    def test_deleted_row_is_returned_and_readd_replaces_tombstone(self):
        self.upsert(20)
        self.delete(20)
        self.assertEqual(self.delta(1, 2), [['1011','2','0'], ['20','remark','0','2','delete']])
        self.upsert(20)
        # Old bounded range is now empty; the newer row is picked up in the next round.
        self.assertEqual(self.delta(1, 2), [['1011','3','0']])
        self.assertEqual(self.delta(2, 3), [['1011','3','0'], ['20','remark','0','3','upsert']])
        self.assertEqual(self.query('SELECT relation_id,COUNT(*) FROM friend GROUP BY relation_id;'),
                         [['201020','1']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM user_list_change;'), [['0']])

    def test_duplicate_delete_does_not_advance_ver(self):
        self.upsert(20)
        self.delete(20)
        self.delete(20)
        self.delete(30)
        self.assertEqual(self.query('SELECT ver FROM user_list_state;'), [['2']])
        self.assertEqual(self.query('SELECT ver,deleted_ts FROM friend;'), [['2','1000']])

    def test_remark_refresh_collapses_to_latest_row(self):
        self.upsert(20)
        self.upsert(20, remark='new remark')
        self.assertEqual(self.delta(0, 2),
                         [['1011','2','0'], ['20','new remark','0','2','upsert']])

    def test_private_remark_projection_tracks_changes_clear_and_cleanup(self):
        self.query("""INSERT INTO conversation(conv_id,creator_uid,conv_type,private_uid_low,private_uid_high)
          VALUES(30,1,1,1,20);
          INSERT INTO user_conversation(uid,conv_id,conv_type,remark,state_ver)
          VALUES(1,30,1,'old',7),(20,30,1,'other side',3),(1,40,2,'group remark',9);""")
        self.upsert(20, remark='Alice')
        self.assertEqual(self.query('SELECT remark,state_ver FROM user_conversation WHERE uid=1 AND conv_id=30;'),
                         [['Alice','8']])
        self.assertEqual(self.query('SELECT conv_id,remark FROM friend;'), [['30','Alice']])
        self.upsert(20, remark='alice')  # Case-only changes must update the cache too.
        self.upsert(20, remark='')
        self.assertEqual(self.query('SELECT remark,state_ver FROM user_conversation WHERE uid=1 AND conv_id=30;'),
                         [['','10']])
        self.upsert(20, remark='保留备注')
        self.delete(20)
        self.assertEqual(self.query('SELECT remark FROM user_conversation WHERE uid=1 AND conv_id=30;'),
                         [['保留备注']])
        self.query('SET @uid=1,@cutoff=5,@now_ts=2000;' + self.blocks['FRIEND_TOMBSTONE_CLEANUP'])
        self.assertEqual(self.query('SELECT uid,conv_id,remark,state_ver FROM user_conversation ORDER BY uid,conv_id;'),
                         [['1','30','','12'], ['1','40','group remark','9'], ['20','30','other side','3']])

    def test_private_created_after_friend_initializes_cached_remark(self):
        self.upsert(20, remark='existing friend')
        self.query("""INSERT INTO conversation(conv_id,creator_uid,conv_type,private_uid_low,private_uid_high)
          VALUES(30,1,1,1,20);
          INSERT INTO user_conversation(uid,conv_id,conv_type) VALUES(1,30,1);""")
        self.query('SET @uid=1,@friend_uid=20,@conv_id=30,@now_ts=1000; START TRANSACTION;'
                   'SELECT ver INTO @v FROM user_list_state WHERE uid=1 AND list_type=1 FOR UPDATE;'
                   + self.blocks['PRIVATE_REMARK_INIT'] + ' COMMIT;')
        self.assertEqual(self.query('SELECT remark,state_ver FROM user_conversation;'), [['existing friend','1']])
        self.assertEqual(self.query('SELECT conv_id FROM friend;'), [['30']])

    def test_row_moving_beyond_fixed_upper_bound_is_read_next_round(self):
        self.upsert(20)
        self.upsert(30)
        self.upsert(20, remark='new')
        self.assertEqual(self.delta(0, 2), [['1011','3','0'], ['30','remark','0','2','upsert']])
        self.assertEqual(self.delta(2, 3), [['1011','3','0'], ['20','new','0','3','upsert']])
        # A page with no remaining rows still completes at until, not MAX(returned ver).
        self.assertEqual(self.delta(3, 3), [['1011','3','0']])

    def test_snapshot_keeps_watermark_and_rows_consistent(self):
        self.upsert(20)
        reader = self.session()
        reader.execute("""USE chat; SET TRANSACTION ISOLATION LEVEL REPEATABLE READ;
          START TRANSACTION WITH CONSISTENT SNAPSHOT;""")
        self.assertEqual(reader.execute('SELECT ver FROM user_list_state;'), [['1']])
        self.delete(20)
        self.assertEqual(reader.execute('SELECT ver FROM user_list_state; '
                                        'SELECT ver,deleted_ts FROM friend;'), [['1'], ['1','0']])
        reader.execute('COMMIT;')
        self.assertEqual(self.query('SELECT ver FROM user_list_state; SELECT ver FROM friend;'),
                         [['2'], ['2']])

    def test_tombstone_cleanup_is_atomic_and_preserves_active_rows(self):
        self.upsert(20)  # Active v1 must survive cleanup through v3.
        self.upsert(30)
        self.delete(30)  # Tombstone v3.
        self.upsert(40)
        self.delete(40)  # Tombstone v5 must also survive.
        reader = self.session()
        reader.execute("""USE chat; SET TRANSACTION ISOLATION LEVEL REPEATABLE READ;
          START TRANSACTION WITH CONSISTENT SNAPSHOT; SELECT ver FROM user_list_state;""")
        self.query('SET @uid=1,@cutoff=3,@now_ts=2000;' + self.blocks['FRIEND_TOMBSTONE_CLEANUP'])
        self.assertEqual(self.query('SELECT ver,floor_ver FROM user_list_state;'), [['5','3']])
        self.assertEqual(self.query('SELECT friend_uid,ver FROM friend ORDER BY friend_uid;'),
                         [['20','1'], ['40','5']])
        self.assertEqual(reader.execute('SELECT floor_ver FROM user_list_state; '
                                        'SELECT COUNT(*) FROM friend;'), [['0'], ['3']])
        reader.execute('COMMIT;')
        self.assertEqual(self.query('SELECT 2<floor_ver,3<floor_ver FROM user_list_state;'),
                         [['1','0']])
        # Current DDL has no CHECK: services validate cutoff<=ver before cleanup.
        # Recreating a physically cleaned relation still gets a newer ver.
        self.upsert(30)
        self.assertEqual(self.query('SELECT ver,deleted_ts FROM friend WHERE friend_uid=30;'),
                         [['6','0']])

    def group_update(self, conv_id, deleted=0, role=0):
        self.query(f"START TRANSACTION; SET @uid=1,@conv_id={conv_id},@role={role},"
                   f"@removed_ts={deleted},@now_ts=1000;"
                   + self.blocks['GROUP_LIST_UPDATE'] + 'COMMIT;')

    def group_delta(self, after, until):
        return self.query(f'SET @uid=1,@after={after},@until={until};' + self.blocks['DELTA_PAGE'])

    def test_group_delete_rejoin_cleanup_and_personal_state_are_independent(self):
        self.upsert(20)
        self.state(kind=2)
        self.query("INSERT INTO user_conversation (uid,conv_id,remark) VALUES (1,30,'remark'),(1,40,'keep');")
        self.group_update(30, role=2)
        self.query('UPDATE user_conversation SET deleted_ts=1000,state_ver=8 WHERE conv_id=30;')
        self.assertEqual(self.group_delta(0,1), [['1012','1','0'], ['30','2','1','upsert']])
        self.assertEqual(self.query('SET @uid=1,@after_object=0,@max_object=40;'
                                   + self.blocks['GROUP_FULL_PAGE']), [['30','2','1']])
        self.group_update(30, deleted=1000)
        self.assertEqual(self.group_delta(1,2), [['1012','2','0'], ['30','0','2','delete']])
        self.group_update(30, role=1)
        self.assertEqual(self.group_delta(1,2), [['1012','3','0']])
        self.assertEqual(self.group_delta(2,3), [['1012','3','0'], ['30','1','3','upsert']])
        self.group_update(40, deleted=1000)
        self.query('SET @uid=1,@cutoff=4,@now_ts=2000;' + self.blocks['LOG_CLEANUP'])
        self.assertEqual(self.query('SELECT conv_id,group_ver,removed_ts,remark,state_ver '
                                   'FROM user_conversation ORDER BY conv_id;'),
                         [['30','3','0','remark','8'], ['40','0','1000','keep','0']])
        self.group_update(40)
        self.assertEqual(self.group_delta(4,5), [['1012','5','4'], ['40','0','5','upsert']])
        self.assertEqual(self.query('SELECT friend_uid,ver FROM friend;'), [['20','1']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM user_list_change;'), [['0']])

    def test_bootstrap_catchup_covers_changes_behind_full_scan_cursor(self):
        self.upsert(20)
        self.upsert(40)
        baseline = 2
        full = self.blocks['FRIEND_FULL_PAGE'].replace('LIMIT 101', 'LIMIT 1')
        first = self.query('SET @uid=1,@after_object=0,@max_object=40;' + full)
        self.assertEqual(first[0][1], '20')
        self.upsert(10)
        self.delete(20)
        self.upsert(80)
        rest = self.query('SET @uid=1,@after_object=20,@max_object=40;' + full)
        self.assertEqual(rest[0][1], '40')
        rows = self.delta(baseline, 5)[1:]
        self.assertEqual([(r[0], r[4]) for r in rows],
                         [('10','upsert'), ('20','delete'), ('80','upsert')])

    def test_ten_thousand_friends_and_groups_use_keyset_pagination(self):
        friends = ','.join(f'({n+100000},1,{n+10000},{n})' for n in range(1,10001))
        groups = ','.join(f'({n+20000},1,2,1,1)' for n in range(1,10001))
        memberships = ','.join(f'(1,{n+20000},2,2,{n})' for n in range(1,10001))
        self.query('START TRANSACTION; INSERT INTO user_list_state (state_id,uid,list_type,ver)'
                   ' VALUES (1011,1,1,10000),(1012,1,2,10000);'
                   'INSERT INTO friend (relation_id,uid,friend_uid,ver) VALUES ' + friends + ';'
                   'INSERT INTO conversation (conv_id,creator_uid,conv_type,member_count,member_ver) VALUES '
                   + groups + '; INSERT INTO user_conversation (uid,conv_id,role,conv_type,group_ver) VALUES '
                   + memberships + '; COMMIT;')
        for name, maximum, expected, column in (
            ('FRIEND_FULL_PAGE',20000,list(range(10001,20001)),1),
            ('GROUP_FULL_PAGE',30000,list(range(20001,30001)),0),
        ):
            result, after = [], 0
            while True:
                rows = self.query(f'SET @uid=1,@after_object={after},@max_object={maximum};'
                                  + self.blocks[name].replace('LIMIT 101', 'LIMIT 1001'))
                page = rows[:1000]
                if not page:
                    break
                result.extend(int(row[column]) for row in page)
                after = result[-1]
                if len(rows) <= 1000:
                    break
            self.assertEqual(result, expected)
        result, after = [], 0
        while after < 10000:
            rows = self.delta(after, 10000)[1:]
            page = rows[:100]
            result.extend(int(row[0]) for row in page)
            after = int(page[-1][3]) if len(rows)>100 else 10000
        self.assertEqual(result, list(range(10001,20001)))
        plan = self.query("""EXPLAIN SELECT friend_uid,remark,source,ver,deleted_ts FROM friend
          FORCE INDEX (idx_uid_ver) WHERE uid=1 AND ver>9900 AND ver<=10000
          ORDER BY ver,friend_uid LIMIT 101;""")[0]
        self.assertEqual(plan[6], 'idx_uid_ver')
        self.assertEqual(plan[4], 'range')
        self.assertNotIn('filesort', plan[-1])
        group_plan = self.query("""EXPLAIN SELECT conv_id,role,group_ver FROM user_conversation
          WHERE uid=1 AND conv_type=2 AND group_ver>9900 AND group_ver<=10000
          ORDER BY group_ver,conv_id LIMIT 101;""")[0]
        self.assertEqual(group_plan[6], 'idx_user_group_ver')
        self.assertEqual(group_plan[4], 'range')
        self.assertNotIn('filesort', group_plan[-1])
        group_rows = self.group_delta(9900,10000)[1:]
        self.assertEqual([int(r[0]) for r in group_rows], list(range(29901,30001)))

    def test_hundred_thousand_member_group_has_indexed_member_pages(self):
        self.query('''INSERT INTO conversation (conv_id,creator_uid,conv_type,member_count)
          VALUES (30,1,2,100000);
          INSERT INTO group_config (config_id,conv_id) VALUES (100,30);''')
        members = ','.join(f'(30,{n},{2 if n == 1 else 0})' for n in range(1,100001))
        self.query('INSERT INTO conversation_member (conv_id,member_uid,role) VALUES ' + members + ';')
        self.assertEqual(self.query('SELECT member_limit FROM group_config;'), [['100000']])
        self.assertEqual(self.query('''SELECT COUNT(*) FROM conversation_member
          WHERE conv_id=30 AND member_status=0;'''), [['100000']])
        self.assertEqual(self.query('''SELECT member_uid FROM conversation_member
          WHERE conv_id=30 AND member_status=0 AND member_uid>99990
          ORDER BY member_uid LIMIT 100;'''), [[str(n)] for n in range(99991,100001)])
        plan = self.query('''EXPLAIN SELECT member_uid FROM conversation_member
          FORCE INDEX (idx_conv_members) WHERE conv_id=30 AND member_status=0 AND member_uid>99990
          ORDER BY member_uid LIMIT 100;''')[0]
        self.assertEqual(plan[6], 'idx_conv_members')
        self.assertNotIn('filesort', plan[-1])
        # Hiding the conversation must not remove the user from the group list.
        self.query('INSERT INTO user_conversation (uid,conv_id,conv_type,deleted_ts) VALUES (2,30,2,1000);')
        self.assertEqual(self.query('SET @uid=2,@after_object=0,@max_object=30;'
                                   + self.blocks['GROUP_FULL_PAGE']), [['30','0','0']])
        self.query('''UPDATE user_conversation SET member_status=1,removed_ts=1000 WHERE uid=2 AND conv_id=30;
          UPDATE conversation_member SET member_status=1 WHERE conv_id=30 AND member_uid=2;
          UPDATE conversation SET member_count=member_count-1 WHERE conv_id=30;''')
        self.assertEqual(self.query('SET @uid=2,@after_object=0,@max_object=30;'
                                   + self.blocks['GROUP_FULL_PAGE']), [])

if __name__ == '__main__':
    import unittest
    unittest.main()
