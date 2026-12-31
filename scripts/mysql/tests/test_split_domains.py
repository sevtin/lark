"""Current chat/message DDL ownership and read-model contracts."""
from pathlib import Path
from mysql_test_support import MysqlTestCase

CURRENT = Path(__file__).resolve().parents[1]


class SplitDomainsTest(MysqlTestCase):
    def setUp(self):
        self.sql("CREATE DATABASE IF NOT EXISTS message; DROP TABLE IF EXISTS message.seq_counters; DROP TABLE IF EXISTS message.seq_namespaces;", use_db=False)
        for name in ('schema_message.sql',
                     'schema_conversation.sql'):
            self.sql((CURRENT / name).read_text(), use_db=False)

    def test_each_database_has_only_its_owned_tables(self):
        self.assert_owned_tables()

    def assert_owned_tables(self):
        rows = self.sql("""SELECT TABLE_SCHEMA,TABLE_NAME FROM information_schema.TABLES
          WHERE TABLE_SCHEMA IN ('message','chat')""", use_db=False)
        actual = {}
        for database, table in rows:
            actual.setdefault(database, set()).add(table)
        expected = {
            'message': {'message', 'message_user_rule',
                           'message_change',
                           'message_read_state', 'message_commit_head',
                           'message_request_receipt',
                           'message_outbox', 'service_state', 'seq_namespaces', 'seq_counters'},
            'chat': {'conversation', 'conversation_member', 'user_conversation',
                                'service_state'},
        }
        for tables in expected.values():
            tables.update({'conversation_sync_pending', 'conversation_sync_change', 'conversation_sync_clock'})
        self.assertEqual(actual, expected)

    def test_member_count_difference(self):
        self.sql("""
          INSERT INTO message.message_commit_head (conv_id,msg_seq,event_seq,total_msg_count) VALUES (1,90,120,4);
          INSERT INTO message.message_read_state (conv_id,uid,read_seq,state_ver,msg_count)
          VALUES (1,10,50,3,2),(1,11,0,0,-1);
        """, use_db=False)
        self.assertEqual(self.sql("""SELECT uid,total_msg_count-msg_count FROM message.message_commit_head
          JOIN message.message_read_state USING(conv_id) ORDER BY uid"""), [['10','2'],['11','5']])

    def test_no_cross_database_constraints_or_message_watermark_in_conversation(self):
        rows = self.sql("""SELECT CONSTRAINT_NAME FROM information_schema.REFERENTIAL_CONSTRAINTS
          WHERE CONSTRAINT_SCHEMA IN ('message','chat')
          AND UNIQUE_CONSTRAINT_SCHEMA <> CONSTRAINT_SCHEMA""", use_db=False)
        self.assertEqual(rows, [])
        rows = self.sql("""SELECT COLUMN_NAME FROM information_schema.COLUMNS
          WHERE TABLE_SCHEMA='chat' AND TABLE_NAME='conversation'
          AND COLUMN_NAME IN ('last_seq_id','last_srv_ts','last_event_seq','event_floor')""", use_db=False)
        self.assertEqual(rows, [])

    def test_previews_live_on_commit_and_personal_state(self):
        for table in ('message_commit_head', 'message_read_state'):
            rows = self.sql(f"""SELECT COLUMN_NAME FROM information_schema.COLUMNS
              WHERE TABLE_SCHEMA='message' AND TABLE_NAME='{table}'
              AND COLUMN_NAME LIKE 'preview%' ORDER BY ORDINAL_POSITION""", use_db=False)
            self.assertEqual([row[0] for row in rows],
                             ['preview_msg_seq', 'preview_visible_from_seq', 'preview_srv_ts'])

    def test_user_conversation_index_covers_visibility_boundary(self):
        rows = self.sql("""SELECT COLUMN_NAME FROM information_schema.STATISTICS
          WHERE TABLE_SCHEMA='chat' AND TABLE_NAME='user_conversation'
          AND INDEX_NAME='idx_user_conversations' ORDER BY SEQ_IN_INDEX""", use_db=False)
        self.assertEqual([row[0] for row in rows],
                         ['uid', 'member_status', 'conv_id', 'min_visible_seq', 'clear_seq', 'role'])

    def test_membership_primary_key_groups_a_conversations_members(self):
        rows = self.sql("""SELECT COLUMN_NAME FROM information_schema.STATISTICS
          WHERE TABLE_SCHEMA='chat' AND TABLE_NAME='conversation_member'
          AND INDEX_NAME='PRIMARY' ORDER BY SEQ_IN_INDEX""", use_db=False)
        self.assertEqual([row[0] for row in rows], ['conv_id','member_uid'])

    def test_current_schema_leaves_summary_boundaries_to_program(self):
        self.sql("""INSERT INTO message.message_commit_head
          (conv_id,preview_msg_seq,preview_visible_from_seq,preview_srv_ts)
          VALUES (1,0,0,1),(2,2,3,1)""")

    def test_message_ddl_rebuild_keeps_sequence_reservations(self):
        self.sql("""INSERT INTO message.seq_namespaces VALUES ('keep-watermark','fast',10000);
          INSERT INTO message.seq_counters(namespace,conv_id,high_watermark) VALUES ('keep-watermark',1,20000);""", use_db=False)
        self.sql((CURRENT / 'schema_message.sql').read_text(), use_db=False)
        self.assertEqual(self.sql("SELECT high_watermark FROM message.seq_counters WHERE namespace='keep-watermark' AND conv_id=1;"), [['20000']])
