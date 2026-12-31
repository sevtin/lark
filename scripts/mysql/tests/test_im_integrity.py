"""Current IM schema and full initialization on isolated MySQL."""
from pathlib import Path
import re

from mysql_test_support import MysqlTestCase

CURRENT = Path(__file__).resolve().parents[1]
FILES = ('schema_user.sql', 'schema_conversation.sql', 'schema_friend.sql',
         'schema_group.sql', 'schema_user_list.sql', 'schema_message.sql',
         'schema_message_relation.sql')


class ImIntegrityTest(MysqlTestCase):
    def setUp(self):
        self.sql('DROP DATABASE IF EXISTS chat; '
                 'DROP DATABASE IF EXISTS message;', use_db=False)
        for name in FILES:
            self.sql((CURRENT / name).read_text(), use_db=False)

    def test_current_schema_has_no_business_checks_but_keeps_unique_keys(self):
        self.assertEqual(self.sql("SELECT CONSTRAINT_SCHEMA,TABLE_NAME,CONSTRAINT_NAME "
                                  "FROM information_schema.TABLE_CONSTRAINTS "
                                  "WHERE CONSTRAINT_SCHEMA IN ('message','chat') "
                                  "AND CONSTRAINT_TYPE='CHECK';"), [])
        # Deliberately invalid business states are accepted by SQL; services must validate them.
        self.sql("""INSERT INTO chat.conversation
          (conv_id,creator_uid,conv_type,private_uid_low,private_uid_high)
          VALUES(1,10,1,NULL,NULL),(2,10,1,20,10),(3,10,9,NULL,NULL);
          INSERT INTO chat.friend(relation_id,uid,friend_uid) VALUES(1,10,10);
          INSERT INTO chat.group_config(config_id,conv_id,member_limit) VALUES(1,30,0);""")
        self.sql("""INSERT INTO chat.conversation
          (conv_id,creator_uid,conv_type,private_uid_low,private_uid_high)
          VALUES(4,10,1,20,10);""", error=1062)
        self.sql('INSERT INTO chat.friend(relation_id,uid,friend_uid) VALUES(2,10,10);',
                 error=1062)

    def test_receipts_default_to_no_expiry_and_indexed_expiry_excludes_them(self):
        self.sql('''INSERT INTO message.message_request_receipt
          (sender_uid,operation,request_uuid,conv_id,request_hash)
          VALUES(10,'send','00112233-4455-6677-8899-aabbccddeeff',30,REPEAT('a',64));
          INSERT INTO message.message_request_receipt
          (sender_uid,operation,request_uuid,conv_id,request_hash,expires_ts)
          VALUES(20,'send','00112233-4455-6677-8899-aabbccddeeff',30,REPEAT('b',64),1000);''')
        self.assertEqual(self.sql('SELECT sender_uid FROM message.message_request_receipt '
                                  'WHERE expires_ts>0 AND expires_ts<=2000 ORDER BY expires_ts LIMIT 100;'),
                         [['20']])
        self.assertEqual(self.sql('SELECT COUNT(*) FROM information_schema.STATISTICS '
                                  "WHERE TABLE_SCHEMA='message' AND TABLE_NAME='message_request_receipt' "
                                  "AND INDEX_NAME='idx_receipt_expiry' AND COLUMN_NAME='expires_ts';"), [['1']])

    def test_complete_reset_removes_supplemental_and_obsolete_rows(self):
        self.sql('''INSERT INTO chat.friend(relation_id,uid,friend_uid) VALUES(1,10,20);
          INSERT INTO chat.group_config(config_id,conv_id) VALUES(1,30);
          INSERT INTO chat.user_list_state(state_id,uid,list_type) VALUES(1,10,1);
          INSERT INTO message.message_user_delete(conv_id,uid,msg_seq) VALUES(30,10,1);
          CREATE TABLE message.obsolete_table(id int); INSERT INTO message.obsolete_table VALUES(1);''')
        script = (CURRENT / 'reset_all.sql').read_text()
        # Resolve mysql client SOURCE paths against the repository, independent of runner cwd.
        script = re.sub(r'^SOURCE scripts/mysql/(.+);$',
                        lambda m: (CURRENT / m[1]).read_text(), script, flags=re.M)
        self.sql(script, use_db=False)
        for database, table in (('chat','friend'), ('chat','group_config'),
                                ('chat','user_list_state'), ('message','message_user_delete')):
            self.assertEqual(self.sql(f'SELECT COUNT(*) FROM {database}.{table};'), [['0']])
        self.assertEqual(self.sql("SELECT TABLE_NAME FROM information_schema.TABLES "
                                  "WHERE TABLE_SCHEMA='message' AND TABLE_NAME='obsolete_table';"), [])
