"""API relation DDL on an isolated MySQL 8.0 instance."""
from pathlib import Path

from mysql_test_support import MysqlTestCase


CURRENT = Path(__file__).resolve().parents[1]
USER_DDL = 'schema_user.sql'
CONVERSATION_DDL = (
    'schema_friend.sql',
    'schema_group.sql',
    'schema_user_list.sql',
)
MESSAGE_DDL = 'schema_message_relation.sql'
NEW_TABLES = {
    'chat': {
        'user_config': 'config_id', 'user_session': 'session_id',
        'friend': 'relation_id', 'user_block': 'block_id',
        'friend_request': 'request_id', 'group_config': 'config_id',
        'group_notice': 'notice_id', 'group_request': 'request_id',
        'user_list_state': 'state_id', 'user_list_change': 'change_id',
    },
    'message': {'message_pin': 'pin_id'},
}


class ApiRelationsTest(MysqlTestCase):
    def setUp(self):
        # These databases exist only inside this class's random, network-isolated container.
        self.sql('''DROP DATABASE IF EXISTS chat;
          DROP DATABASE IF EXISTS message;
          CREATE DATABASE chat CHARACTER SET utf8mb4;
          USE chat;''' + (CURRENT / USER_DDL).read_text(),
                 use_db=False)
        for filename in (
            'schema_message.sql',
            'schema_conversation.sql',
            *CONVERSATION_DDL, MESSAGE_DDL,
        ):
            self.sql((CURRENT / filename).read_text(), use_db=False)

    def test_snowflake_primary_keys_and_domain_ownership(self):
        for database, tables in NEW_TABLES.items():
            for table, key in tables.items():
                self.assertEqual(self.sql(f'''SELECT s.COLUMN_NAME,c.COLUMN_TYPE,c.EXTRA
                  FROM information_schema.STATISTICS s
                  JOIN information_schema.COLUMNS c
                    ON c.TABLE_SCHEMA=s.TABLE_SCHEMA AND c.TABLE_NAME=s.TABLE_NAME
                    AND c.COLUMN_NAME=s.COLUMN_NAME
                  WHERE s.TABLE_SCHEMA='{database}' AND s.TABLE_NAME='{table}'
                    AND s.INDEX_NAME='PRIMARY' ORDER BY s.SEQ_IN_INDEX;'''),
                    [[key, 'bigint unsigned', '']])
                self.assertEqual(self.sql(f'''SELECT ENGINE,TABLE_COLLATION
                  FROM information_schema.TABLES
                  WHERE TABLE_SCHEMA='{database}' AND TABLE_NAME='{table}';'''),
                    [['InnoDB', 'utf8mb4_0900_ai_ci']])
        self.assertEqual(self.sql('''SELECT CONSTRAINT_NAME
          FROM information_schema.REFERENTIAL_CONSTRAINTS
          WHERE CONSTRAINT_SCHEMA IN ('chat','message')
            AND UNIQUE_CONSTRAINT_SCHEMA<>CONSTRAINT_SCHEMA;'''), [])

    def test_account_and_conversation_ids_auto_increment_from_100000(self):
        for table, key, extra in (
            ('user_account', 'uid', ''),
            ('conversation', 'conv_id', 'creator_uid,conv_type'),
        ):
            self.assertEqual(self.sql(f'''SELECT COLUMN_TYPE,EXTRA FROM information_schema.COLUMNS
              WHERE TABLE_SCHEMA='chat' AND TABLE_NAME='{table}' AND COLUMN_NAME='{key}';'''),
                             [['bigint unsigned', 'auto_increment']])
            columns = f'({extra})' if extra else '()'
            values = '(1,1)' if extra else '()'
            self.sql(f'INSERT INTO chat.{table} {columns} VALUES {values},{values};')
            self.assertEqual(self.sql(f'SELECT {key} FROM chat.{table} ORDER BY {key};'),
                             [['100000'], ['100001']])

    def test_supplemental_ddl_is_repeatable_and_keeps_business_rows(self):
        self.sql('''INSERT INTO chat.user_config (config_id,uid) VALUES (101,10);
          INSERT INTO chat.friend (relation_id,uid,friend_uid) VALUES (102,10,20);
          INSERT INTO message.message_pin (pin_id,conv_id,msg_seq,operator_uid)
            VALUES (103,30,1,10);''')
        for filename in (*CONVERSATION_DDL, MESSAGE_DDL):
            self.sql((CURRENT / filename).read_text(), use_db=False)
        self.assertEqual(self.sql('SELECT config_id FROM chat.user_config;'), [['101']])
        self.assertEqual(self.sql('SELECT relation_id FROM chat.friend;'), [['102']])
        self.assertEqual(self.sql('SELECT pin_id FROM message.message_pin;'), [['103']])

    def test_user_initialization_rebuilds_all_four_tables(self):
        self.sql('''INSERT INTO chat.user_account (uid,account_id) VALUES (10,'test');
          INSERT INTO chat.user_profile (uid,nickname) VALUES (10,'test');
          INSERT INTO chat.user_config (config_id,uid) VALUES (101,10);
          INSERT INTO chat.user_session (session_id,uid,device_id,platform)
            VALUES (102,10,'device-A',1);''')
        self.sql('USE chat;\n' + (CURRENT / USER_DDL).read_text(), use_db=False)
        for table in ('user_account', 'user_profile', 'user_config', 'user_session'):
            self.assertEqual(self.sql(f'SELECT COUNT(*) FROM chat.{table};'), [['0']])

    def test_user_ddl_selects_its_own_database(self):
        rows = self.sql('USE message;\n' + (CURRENT / USER_DDL).read_text()
                        + '\nSELECT DATABASE();', use_db=False)
        self.assertEqual(rows, [['chat']])
        self.assertEqual(self.sql('''SELECT TABLE_SCHEMA FROM information_schema.TABLES
          WHERE TABLE_NAME='user_account' ORDER BY TABLE_SCHEMA;'''), [['chat']])

    def test_unset_account_identifiers_do_not_conflict(self):
        self.sql('INSERT INTO chat.user_account (uid) VALUES (10),(20);')
        self.assertEqual(self.sql('SELECT COUNT(*) FROM chat.user_account;'), [['2']])

    def test_active_account_ids_are_unique_and_deleted_ones_can_be_reused(self):
        self.sql("INSERT INTO chat.user_account (uid,account_id) VALUES (10,'alice');")
        self.sql("INSERT INTO chat.user_account (uid,account_id) VALUES (20,'alice');", error=1062)
        # Two generations may be deleted in the same millisecond; tombstones must not collide.
        for old_uid, new_uid in ((10,20), (20,30)):
            self.sql(f"""UPDATE chat.user_account SET deleted_ts=1000 WHERE uid={old_uid};
              INSERT INTO chat.user_account (uid,account_id) VALUES ({new_uid},'alice');""")
        self.assertEqual(self.sql('SELECT COUNT(*) FROM chat.user_account WHERE deleted_ts=0;'),
                         [['1']])

    def test_phone_is_unique_per_country_and_unbound_accounts_do_not_conflict(self):
        self.sql("""INSERT INTO chat.user_account (uid,account_id,country_code,phone)
          VALUES (10,'alice','+86','13800000000');""")
        duplicate = """INSERT INTO chat.user_account (uid,account_id,country_code,phone)
          VALUES (20,'bob','+86','13800000000');"""
        self.sql(duplicate, error=1062)
        self.sql('UPDATE chat.user_account SET deleted_ts=1000 WHERE uid=10;')
        self.sql(duplicate, error=1062)
        self.sql("""INSERT INTO chat.user_account (uid,account_id,country_code,phone)
          VALUES (30,'other-country','+81','13800000000'),
                 (40,'unbound-1','+86',NULL),(50,'unbound-2','+86',NULL);""")
        self.assertEqual(self.sql('SELECT COUNT(*) FROM chat.user_account;'), [['4']])

    def test_encoded_password_hash_is_not_truncated(self):
        self.sql("""INSERT INTO chat.user_account (uid,account_id,password_hash)
          VALUES (10,'alice',REPEAT('a',128));""")
        self.assertEqual(self.sql('SELECT password_hash FROM chat.user_account;'), [['a' * 128]])

    def test_friend_relation_restore_and_independent_block(self):
        self.sql('''INSERT INTO chat.friend (relation_id,uid,friend_uid,remark)
          VALUES (101,10,20,'好友🐦'),(102,20,10,'');
          UPDATE chat.friend SET deleted_ts=1000 WHERE uid=10;''')
        self.sql('''INSERT INTO chat.friend (relation_id,uid,friend_uid)
          VALUES (103,10,20);''', error=1062)
        self.sql('''UPDATE chat.friend SET deleted_ts=0 WHERE relation_id=101;
          INSERT INTO chat.user_block (block_id,uid,blocked_uid)
            VALUES (104,10,99);
          UPDATE chat.friend SET deleted_ts=2000;''')
        self.assertEqual(self.sql('SELECT remark FROM chat.friend WHERE relation_id=101;'),
                         [['好友🐦']])
        self.assertEqual(self.sql('SELECT blocked_uid,deleted_ts FROM chat.user_block;'),
                         [['99', '0']])

    def test_pending_requests_are_unique_and_keep_history(self):
        cases = (
            ('friend_request', 'sender_uid,receiver_uid', '10,20'),
            ('group_request', 'conv_id,applicant_uid', '30,10'),
        )
        for table, columns, values in cases:
            target = f'chat.{table}'
            self.sql(f'INSERT INTO {target} (request_id,{columns}) VALUES (101,{values});')
            self.sql(f'INSERT INTO {target} (request_id,{columns}) VALUES (102,{values});',
                     error=1062)
            self.sql(f'''UPDATE {target} SET status=2,handler_uid=20,handled_ts=1000
              WHERE request_id=101 AND status=0;
              INSERT INTO {target} (request_id,{columns}) VALUES (102,{values});
              UPDATE {target} SET status=4 WHERE request_id=102;
              INSERT INTO {target} (request_id,{columns}) VALUES (103,{values});''')
            self.assertEqual(self.sql(f'SELECT status,pending_flag FROM {target} ORDER BY request_id;'),
                             [['2', 'NULL'], ['4', 'NULL'], ['0', '1']])
            self.sql(f'''UPDATE {target} SET status=1,handler_uid=20 WHERE request_id=103 AND status=0;
              UPDATE {target} SET status=2,handler_uid=99 WHERE request_id=103 AND status=0;''')
            self.assertEqual(self.sql(f'SELECT status,handler_uid FROM {target} WHERE request_id=103;'),
                             [['1', '20']])

    def test_session_rotation_revocation_and_unique_device(self):
        self.sql("""INSERT INTO chat.user_session
          (session_id,uid,device_id,platform,refresh_token_hash,expires_ts)
          VALUES (101,10,'device-A',1,REPEAT('a',64),5000);""")
        self.sql("""INSERT INTO chat.user_session (session_id,uid,device_id,platform)
          VALUES (102,10,'device-A',1);""", error=1062)
        self.sql("""UPDATE chat.user_session SET refresh_token_hash=REPEAT('b',64),token_ver=2
          WHERE session_id=101 AND refresh_token_hash=REPEAT('a',64) AND token_ver=1;
          UPDATE chat.user_session SET refresh_token_hash=REPEAT('c',64),token_ver=2
          WHERE session_id=101 AND refresh_token_hash=REPEAT('a',64) AND token_ver=1;""")
        self.assertEqual(self.sql('SELECT refresh_token_hash,token_ver FROM chat.user_session;'),
                         [['b' * 64, '2']])
        self.sql("""UPDATE chat.user_session
          SET refresh_token_hash=NULL,token_ver=token_ver+1,revoked_ts=1000,deleted_ts=1000;
          INSERT INTO chat.user_session (session_id,uid,device_id,platform)
          VALUES (102,10,'device-B',1),(103,10,'device-a',1);""")
        self.assertEqual(self.sql('SELECT COUNT(*) FROM chat.user_session WHERE refresh_token_hash IS NULL;'),
                         [['3']])

    def test_group_config_and_notice_are_one_per_group(self):
        self.sql('''INSERT INTO chat.group_config (config_id,conv_id) VALUES (101,30);
          INSERT INTO chat.group_notice (notice_id,conv_id,content,publisher_uid)
            VALUES (102,30,'欢迎🐦',10);''')
        self.sql('INSERT INTO chat.group_config (config_id,conv_id) VALUES (103,30);',
                 error=1062)
        self.sql('''INSERT INTO chat.group_notice (notice_id,conv_id,content,publisher_uid)
          VALUES (104,30,'重复公告',20);''', error=1062)
        self.sql('''UPDATE chat.group_notice SET content='新公告',ver=ver+1
            WHERE conv_id=30 AND ver=1;
          UPDATE chat.group_notice SET content='旧版本覆盖',ver=ver+1
            WHERE conv_id=30 AND ver=1;''')
        self.assertEqual(self.sql('SELECT content,ver FROM chat.group_notice;'),
                         [['新公告', '2']])

    def test_personal_delete_and_pin_do_not_delete_shared_body(self):
        self.sql('''INSERT INTO message.message
          (conv_id,msg_seq,srv_msg_id,sender_uid,msg_type,body,unread_mode,srv_ts)
          VALUES (30,1,101,10,1,'共享正文',1,1000);
          INSERT INTO message.message_user_delete (conv_id,uid,msg_seq)
            VALUES (30,10,1),(30,20,1);
          INSERT INTO message.message_pin (pin_id,conv_id,msg_seq,operator_uid)
            VALUES (104,30,1,10);
          UPDATE message.message_pin SET deleted_ts=1000 WHERE pin_id=104;''')
        self.sql('''INSERT INTO message.message_user_delete (conv_id,uid,msg_seq)
          VALUES (30,10,1);''', error=1062)
        self.sql('''INSERT INTO message.message_pin (pin_id,conv_id,msg_seq,operator_uid)
          VALUES (106,30,1,10);''', error=1062)
        self.sql('UPDATE message.message_pin SET deleted_ts=0,pinned_ts=2000 WHERE pin_id=104;')
        self.assertEqual(self.sql('SELECT body,deleted_ts FROM message.message;'),
                         [['共享正文', '0']])
        self.assertEqual(self.sql('SELECT pin_id,pinned_ts FROM message.message_pin;'),
                         [['104', '2000']])


if __name__ == '__main__':
    import unittest
    unittest.main()
