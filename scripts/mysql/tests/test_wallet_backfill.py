"""Explicit wallet SQL initialization against an isolated MySQL only."""
from pathlib import Path
from mysql_test_support import MysqlTestCase

ROOT = Path(__file__).resolve().parents[1]


class WalletBackfillTest(MysqlTestCase):
    def setUp(self):
        self.sql('DROP DATABASE IF EXISTS chat;', use_db=False)
        for name in ('schema_user.sql', 'schema_wallet.sql'):
            self.sql((ROOT / name).read_text(), use_db=False)

    def query(self, statement):
        return self.sql('USE chat;\n' + statement, use_db=False)

    def backfill(self):
        return self.sql((ROOT / 'backfill_wallet_users.sql').read_text(), use_db=False)

    def test_missing_records_only_and_rerun_preserves_existing_funds_and_credentials(self):
        self.query("""INSERT INTO user_account(uid,deleted_ts) VALUES(1,0),(2,0),(3,1);
          INSERT INTO wallet(wallet_id,uid,asset_type,currency,balance,frozen_amount,status,ver)
            VALUES(100,1,1,'CNY',123,7,2,5);
          INSERT INTO wallet_security(uid,pay_password_hash,password_ver) VALUES(1,'preserve-test-hash',3);""")
        self.assertEqual(self.backfill(), [['1', '1']])
        self.assertEqual(self.query('SELECT balance,frozen_amount,status,ver FROM wallet WHERE uid=1;'), [['123','7','2','5']])
        self.assertEqual(self.query('SELECT pay_password_hash,password_ver FROM wallet_security WHERE uid=1;'), [['preserve-test-hash','3']])
        self.assertEqual(self.query('SELECT asset_type,currency,balance,frozen_amount,status,ver FROM wallet WHERE uid=2;'), [['1','CNY','0','0','1','0']])
        self.assertEqual(self.query('SELECT pay_password_hash,password_ver FROM wallet_security WHERE uid=2;'), [['','0']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet WHERE uid=3;'), [['0']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet_security WHERE uid=3;'), [['0']])
        self.assertEqual(self.backfill(), [['0', '0']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet_flow;'), [['0']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet_outbox;'), [['0']])

    def test_snowflake_sequence_rolls_into_new_milliseconds_without_collisions(self):
        self.query("""INSERT INTO user_account(uid)
          WITH digit AS (SELECT 0 n UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3
            UNION ALL SELECT 4 UNION ALL SELECT 5 UNION ALL SELECT 6 UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9)
          SELECT 1+a.n+10*b.n+100*c.n+1000*d.n FROM digit a CROSS JOIN digit b CROSS JOIN digit c CROSS JOIN digit d
          WHERE 1+a.n+10*b.n+100*c.n+1000*d.n<=5000;""")
        self.assertEqual(self.backfill(), [['5000', '5000']])
        self.assertEqual(self.query('SELECT COUNT(*),COUNT(DISTINCT wallet_id),MIN((wallet_id>>12)&1023),MAX((wallet_id>>12)&1023) FROM wallet;'), [['5000','5000','1022','1022']])
        self.assertEqual(self.query('SELECT COUNT(DISTINCT wallet_id>>22) FROM wallet;'), [['2']])
        self.assertEqual(self.backfill(), [['0','0']])
