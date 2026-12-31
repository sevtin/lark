"""当前协议的可见历史、计数和预览重建。"""
from pathlib import Path

from mysql_test_support import MysqlTestCase

CURRENT = Path(__file__).resolve().parents[1]
MERGE = (CURRENT / 'merge_message_previews.sql').read_text()
REBUILD = (CURRENT / 'examples/rebuild_message_summary_heads.sql').read_text()


class MessageVisibilityTest(MysqlTestCase):
    def setUp(self):
        for name in ('schema_message.sql', 'schema_message_relation.sql'):
            self.sql((CURRENT / name).read_text(), use_db=False)
        self.sql("""USE message;
          DELETE FROM message_user_delete;
          INSERT INTO message(conv_id,conv_type,msg_seq,srv_msg_id,sender_uid,msg_type,body,
                              visibility_scope,unread_mode,srv_ts,status,ref_seq) VALUES
          (1,2,1,1,7,1,'',0,1,100,1,0),
          (1,2,2,2,7,1,'public',0,1,200,0,0),
          (1,2,3,3,7,11,'old recall',0,0,300,0,1),
          (1,2,4,4,7,1,'restricted',1,1,400,0,0),
          (1,2,5,5,7,1,'',1,1,500,1,0),
          (1,2,6,6,7,11,'restricted recall',1,0,600,0,5);
          INSERT INTO message_user_rule(conv_id,msg_seq,uid) VALUES
          (1,4,7),(1,4,2),(1,5,7),(1,5,2),(1,6,7),(1,6,2);
          INSERT INTO message_commit_head(conv_id,msg_seq,total_msg_count) VALUES (1,6,1);
          INSERT INTO message_read_state(conv_id,uid,msg_count,has_deletes) VALUES (1,2,-1,1);
          INSERT INTO message_user_delete(conv_id,uid,msg_seq) VALUES (1,2,5);
        """)

    def test_preview_origin_and_audience(self):
        for _ in range(2):
            self.sql(REBUILD)
            self.assertEqual(self.sql("""SELECT 0 AS audience_uid,preview_msg_seq,preview_visible_from_seq,preview_srv_ts
                FROM message.message_commit_head UNION ALL
                SELECT uid,preview_msg_seq,preview_visible_from_seq,preview_srv_ts
                FROM message.message_read_state ORDER BY audience_uid"""),
                [['0', '2', '2', '200'], ['2', '6', '5', '600'], ['7', '6', '5', '600']])

            self.assertEqual(self.sql("SELECT msg_count,has_deletes FROM message.message_read_state WHERE uid=2"),
                             [['-1', '1']])

    def prepare_legacy_previews(self):
        self.addCleanup(self.sql, "DROP TABLE IF EXISTS message.message_summary_head")
        self.sql("""USE message;
          ALTER TABLE message_commit_head DROP preview_msg_seq,DROP preview_visible_from_seq,DROP preview_srv_ts;
          ALTER TABLE message_read_state DROP preview_msg_seq,DROP preview_visible_from_seq,DROP preview_srv_ts;
          CREATE TABLE message_summary_head(conv_id BIGINT, audience_uid BIGINT, msg_seq BIGINT,
              visible_from_seq BIGINT, srv_ts BIGINT, PRIMARY KEY(conv_id,audience_uid));
          INSERT INTO message_summary_head VALUES (1,0,2,2,200),(1,2,6,5,600),(1,7,6,5,600);
        """)

    def test_merge_preserves_existing_counts_and_creates_missing_personal_rows(self):
        self.prepare_legacy_previews()
        for _ in range(2):
            self.assertEqual(self.sql(MERGE), [['0'], ['0']])
        self.assertEqual(self.sql("SELECT msg_seq,total_msg_count,preview_msg_seq FROM message.message_commit_head"),
                         [['6', '1', '2']])
        self.assertEqual(self.sql("""SELECT uid,msg_count,has_deletes,preview_msg_seq,preview_visible_from_seq
          FROM message.message_read_state ORDER BY uid"""), [['2','-1','1','6','5'], ['7','0','0','6','5']])
        self.sql("DROP TABLE message.message_summary_head")
        self.assertEqual(self.sql(MERGE), [['no legacy table; no changes']])

    def test_resume_after_first_alter_and_failed_backfill(self):
        self.prepare_legacy_previews()
        self.sql("""USE message;
          ALTER TABLE message_commit_head
            ADD preview_msg_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
            ADD preview_visible_from_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
            ADD preview_srv_ts BIGINT UNSIGNED NOT NULL DEFAULT 0;
          CREATE TRIGGER fail_preview BEFORE INSERT ON message_read_state
            FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='injected failure';""")
        self.sql(MERGE, error=1644)
        self.assertEqual(self.sql("SELECT preview_msg_seq FROM message.message_commit_head"), [['0']])
        self.sql("DROP TRIGGER message.fail_preview")
        self.assertEqual(self.sql(MERGE), [['0'], ['0']])
        self.assertEqual(self.sql("SELECT preview_msg_seq FROM message.message_commit_head"), [['2']])

    def test_merge_rejects_manually_changed_schema(self):
        self.prepare_legacy_previews()
        self.sql("ALTER TABLE message.message_read_state ADD preview_msg_seq BIGINT UNSIGNED NOT NULL DEFAULT 0")
        self.sql(MERGE, error=1644)
        self.sql("""ALTER TABLE message.message_read_state
          ADD preview_visible_from_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
          ADD preview_srv_ts INT NOT NULL DEFAULT 0""")
        self.sql(MERGE, error=1644)
        self.assertEqual(self.sql("""SELECT COUNT(*) FROM information_schema.columns
            WHERE table_schema='message' AND table_name='message_commit_head'
            AND column_name LIKE 'preview%'"""), [['0']])

    def test_merge_rolls_back_if_copied_values_differ(self):
        self.prepare_legacy_previews()
        self.sql("""USE message;
          ALTER TABLE message_read_state
            ADD preview_msg_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
            ADD preview_visible_from_seq BIGINT UNSIGNED NOT NULL DEFAULT 0,
            ADD preview_srv_ts BIGINT UNSIGNED NOT NULL DEFAULT 0;
          CREATE TRIGGER change_sequence BEFORE INSERT ON message_read_state
            FOR EACH ROW SET NEW.preview_msg_seq=1;""")
        self.sql(MERGE, error=1644)
        self.assertEqual(self.sql("SELECT preview_msg_seq FROM message.message_commit_head"), [['0']])
        self.assertEqual(self.sql("SELECT uid,preview_msg_seq FROM message.message_read_state"), [['2', '0']])

    def test_merge_does_not_overwrite_newer_previews(self):
        self.prepare_legacy_previews()
        self.sql(MERGE)
        self.sql("""UPDATE message.message_commit_head SET msg_seq=7,preview_msg_seq=7,
          preview_visible_from_seq=7,preview_srv_ts=700""")
        self.sql(MERGE, error=1644)
        self.assertEqual(self.sql("SELECT preview_msg_seq FROM message.message_commit_head"), [['7']])

    def test_merge_rejects_extra_public_and_personal_previews(self):
        self.prepare_legacy_previews()
        self.sql(MERGE)
        self.sql("""USE message;
          INSERT INTO message_commit_head(conv_id,msg_seq) VALUES (2,1);
          INSERT INTO message_read_state(conv_id,uid,read_seq) VALUES (1,99,3);""")
        self.assertEqual(self.sql(MERGE), [['0'], ['0']])
        for table, key in [('message_commit_head', 'conv_id=2'),
                           ('message_read_state', 'conv_id=1 AND uid=99')]:
            with self.subTest(table=table):
                self.sql(f"""UPDATE message.{table} SET preview_msg_seq=1,
                          preview_visible_from_seq=1,preview_srv_ts=100 WHERE {key}""")
                self.sql(MERGE, error=1644)
                self.assertEqual(self.sql(f"SELECT preview_msg_seq FROM message.{table} WHERE {key}"),
                                 [['1']])
                self.sql(f"UPDATE message.{table} SET preview_msg_seq=0 WHERE {key}")
                self.sql(MERGE, error=1644)
                self.sql(f"""UPDATE message.{table} SET preview_visible_from_seq=0,
                          preview_srv_ts=0 WHERE {key}""")
        self.assertEqual(self.sql(MERGE), [['0'], ['0']])

    def test_merge_rejects_invalid_source_before_ddl(self):
        self.prepare_legacy_previews()
        for seq, origin in [(0, 0), (7, 5), (6, 0), (6, 7)]:
            with self.subTest(seq=seq, origin=origin):
                self.sql(f"""UPDATE message.message_summary_head SET msg_seq={seq},
                    visible_from_seq={origin} WHERE audience_uid=2""")
                self.sql(MERGE, error=1644)
        self.sql("UPDATE message.message_summary_head SET msg_seq=6,visible_from_seq=5 WHERE audience_uid=2")
        self.sql("DELETE FROM message.message_commit_head")
        self.sql(MERGE, error=1644)
        self.assertEqual(self.sql("""SELECT COUNT(*) FROM information_schema.columns
            WHERE table_schema='message' AND table_name IN ('message_commit_head','message_read_state')
            AND column_name LIKE 'preview%'"""), [['0']])

    def test_rebuild_rejects_invalid_candidates_before_replacing_previews(self):
        self.sql("UPDATE message.message_read_state SET preview_msg_seq=4,preview_visible_from_seq=4")
        for statement in [
            "UPDATE message SET ref_seq=6 WHERE msg_seq=6",
            "UPDATE message SET ref_seq=5 WHERE msg_seq=6; UPDATE message_commit_head SET msg_seq=5",
            "DELETE FROM message_commit_head",
        ]:
            with self.subTest(statement=statement):
                self.sql("USE message; " + statement)
                self.sql(REBUILD, error=1644)
                self.assertEqual(self.sql("SELECT uid,preview_msg_seq FROM message.message_read_state"),
                                 [['2', '4']])

    def test_system_tip_without_reference_keeps_its_own_position(self):
        self.sql("""INSERT INTO message.message
          (conv_id,conv_type,msg_seq,srv_msg_id,sender_uid,msg_type,body,srv_ts,unread_mode)
          VALUES (1,2,7,7,0,11,'joined',700,0);
          UPDATE message.message_commit_head SET msg_seq=7 WHERE conv_id=1;""")
        self.sql(REBUILD)
        self.assertEqual(self.sql("SELECT preview_msg_seq,preview_visible_from_seq FROM message.message_commit_head"),
                         [['7', '7']])

    def test_visible_history_and_count(self):
        script = (CURRENT / 'examples/message_read_diffusion.sql').read_text()
        for uid, lower, seqs, unread in [
            (2, 0, ['4', '3', '2'], '2'),
            (2, 2, ['4'], '1'),
            (2, 6, [], '0'),
            (9, 0, ['3', '2'], '1'),
            (9, 2, [], '0'),
        ]:
            with self.subTest(uid=uid, lower=lower):
                rows = self.sql(script.replace('@uid=2', f'@uid={uid}').replace('@lower=0', f'@lower={lower}'))
                self.assertEqual([row[1] for row in rows[:-1]], seqs)
                self.assertEqual(rows[-1], [unread])
