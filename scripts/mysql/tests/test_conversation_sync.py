"""会话同步最终初始化脚本与重复创建检查。"""
from pathlib import Path
import subprocess
import sys
import unittest

from mysql_test_support import MysqlTestCase

ROOT = Path(__file__).resolve().parents[1]
SCHEMA = ROOT / "schema_conversation_sync.sql"


class SyncSchemaTest(unittest.TestCase):
    def test_generated_sync_tables_are_current(self):
        subprocess.run([sys.executable, ROOT / "generate_sync_schema.py", "--check"], check=True)


class SyncPendingSchemaTest(MysqlTestCase):
    def setUp(self):
        self.sql("CREATE DATABASE chat; CREATE DATABASE message;", use_db=False)
        for db in ("chat", "message"):
            self.sql(f"USE {db};" + SCHEMA.read_text(), use_db=False)

    def test_repeat_creation_preserves_queue_and_clock(self):
        initialization = "".join(f"USE {db};" + SCHEMA.read_text() for db in ("chat", "message"))
        read_state = """
            SELECT state_id,revision FROM conversation_sync_clock;
            SELECT uid,conv_id,revision FROM conversation_sync_change;
            SELECT uid,conv_id FROM conversation_sync_pending ORDER BY uid,conv_id;
        """
        states = {}
        for db in ("chat", "message"):
            states[db] = self.sql(f"""
                USE {db};
                UPDATE conversation_sync_clock SET revision=7 WHERE id=1;
                INSERT INTO conversation_sync_change(uid,conv_id,revision) VALUES(42,9,7);
                INSERT INTO conversation_sync_pending(uid,conv_id) VALUES(0,8),(42,9);
                {read_state}
            """)
        self.sql(initialization, use_db=False)
        for db in states:
            self.assertEqual(self.sql(f"USE {db};" + read_state), states[db])
            self.assertEqual(self.sql(f"USE {db}; SELECT COUNT(enqueued_at) FROM conversation_sync_pending;"), [["2"]])
            self.sql(f"USE {db}; UPDATE conversation_sync_pending SET enqueued_at='2026-01-01 00:00:00.123';")
        self.sql(initialization, use_db=False)
        for db in states:
            self.assertEqual(self.sql(f"USE {db};" + read_state), states[db])
            self.assertEqual(self.sql(f"""
                USE {db};
                SELECT COUNT(*) FROM conversation_sync_pending WHERE enqueued_at='2026-01-01 00:00:00.123';
                SELECT COLUMN_NAME FROM information_schema.STATISTICS
                WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='conversation_sync_pending'
                  AND INDEX_NAME='idx_pending_age' ORDER BY SEQ_IN_INDEX;
            """), [["2"], ["enqueued_at"], ["uid"], ["conv_id"]])
