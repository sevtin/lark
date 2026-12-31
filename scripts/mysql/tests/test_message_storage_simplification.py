"""Final message storage contracts on isolated MySQL."""
from pathlib import Path
from mysql_test_support import MysqlTestCase

CURRENT = Path(__file__).resolve().parents[1]


class MessageStorageSimplificationTest(MysqlTestCase):
    def setUp(self):
        self.sql('DROP DATABASE IF EXISTS message; DROP DATABASE IF EXISTS chat;', use_db=False)
        for name in ('schema_message.sql', 'schema_conversation.sql', 'schema_message_relation.sql'):
            self.sql((CURRENT / name).read_text(), use_db=False)

    def assert_current(self):
        self.assertEqual(self.sql("""SELECT TABLE_NAME FROM information_schema.TABLES
          WHERE TABLE_SCHEMA='message' AND TABLE_NAME IN ('message_event','message_mention');"""), [])
        self.assertEqual(self.sql("""SELECT TABLE_NAME,COLUMN_NAME FROM information_schema.COLUMNS
          WHERE TABLE_SCHEMA='message' AND ((TABLE_NAME='message_request_receipt' AND COLUMN_NAME='result')
           OR (TABLE_NAME='message_user_delete' AND COLUMN_NAME='delete_id'));"""), [])
        self.assertEqual(self.sql("""SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX)
          FROM information_schema.STATISTICS WHERE TABLE_SCHEMA='message'
          AND TABLE_NAME='message_user_delete' AND INDEX_NAME='PRIMARY';"""), [['conv_id,uid,msg_seq']])
        self.assertEqual(self.sql("""SELECT GROUP_CONCAT(COLUMN_NAME ORDER BY SEQ_IN_INDEX)
          FROM information_schema.STATISTICS WHERE TABLE_SCHEMA='message'
          AND TABLE_NAME='message_pin' AND INDEX_NAME='idx_conv_pins';"""), [['conv_id,deleted_ts,pin_id']])
        self.assertEqual(self.sql("""SELECT INDEX_NAME FROM information_schema.STATISTICS
          WHERE TABLE_SCHEMA='chat' AND TABLE_NAME='user_conversation' AND INDEX_NAME='idx_user_folder';"""), [])
        self.assertEqual(self.sql("""SELECT COLUMN_NAME FROM information_schema.COLUMNS
          WHERE TABLE_SCHEMA='message' AND TABLE_NAME='message'
          AND COLUMN_NAME IN ('forward_parent_id','sender_platform','sender_avatar','updated_ts')
          ORDER BY COLUMN_NAME;"""), [[x] for x in ('forward_parent_id','sender_avatar','sender_platform','updated_ts')])

    def test_current_schema_and_repeat_initialization(self):
        self.assert_current()
        self.sql((CURRENT / 'schema_message.sql').read_text(), use_db=False)
        self.assert_current()

    def test_personal_delete_scope_and_request_keys(self):
        self.sql('''INSERT INTO message.message_user_delete(conv_id,uid,msg_seq,created_ts)
          VALUES(1,7,3,123),(1,8,3,123),(2,7,3,123);
          INSERT INTO message.message_request_receipt(sender_uid,operation,request_uuid,conv_id,request_hash)
          VALUES(7,'send','00000000-0000-4000-8000-000000000001',1,REPEAT('a',64));''')
        self.sql('INSERT INTO message.message_user_delete(conv_id,uid,msg_seq) VALUES(1,7,3);', error=1062)
        self.sql("""INSERT INTO message.message_request_receipt(sender_uid,operation,request_uuid,conv_id,request_hash)
          VALUES(7,'send','00000000-0000-4000-8000-000000000001',1,REPEAT('b',64));""", error=1062)
        self.assertEqual(self.sql('SELECT COUNT(*) FROM message.message_user_delete;'), [['3']])
        self.assertEqual(self.sql('SELECT request_hash,expires_ts FROM message.message_request_receipt;'), [['a'*64,'0']])

    def test_pin_page_index_supports_id_order_without_sort(self):
        self.sql('''INSERT INTO message.message_pin(pin_id,conv_id,msg_seq,pinned_ts,operator_uid,deleted_ts)
          VALUES(10,1,1,300,7,0),(20,1,2,100,7,0),(30,1,3,200,7,1),(40,2,1,400,7,0);''')
        query = 'SELECT pin_id FROM message.message_pin FORCE INDEX(idx_conv_pins) WHERE conv_id=1 AND deleted_ts=0 AND pin_id<30 ORDER BY pin_id DESC LIMIT 2'
        self.assertEqual(self.sql(query), [['20'],['10']])
        plan = self.sql('EXPLAIN ' + query)
        self.assertEqual(plan[0][6], 'idx_conv_pins')
        self.assertNotIn('filesort', plan[0][-1].lower())
