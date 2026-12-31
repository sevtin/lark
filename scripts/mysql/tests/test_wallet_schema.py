"""Wallet proposal: actual MySQL constraints and transaction boundaries, no dev DB."""
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from uuid import UUID

from mysql_test_support import MysqlTestCase


DDL = (Path(__file__).resolve().parents[1] / 'schema_wallet.sql').read_text()
TRANSFER_VALIDITY_MS = 24 * 60 * 60 * 1000


class WalletSchemaTest(MysqlTestCase):
    def setUp(self):
        self.sql('DROP DATABASE IF EXISTS chat; CREATE DATABASE chat;', use_db=False)
        self.sql(DDL, use_db=False)

    def query(self, statement, *, error=None):
        return self.sql('USE chat;\n' + statement, error=error)

    def create_envelope(self, *, amount=100, count=2):
        self.query(f"""INSERT INTO red_envelope
          (envelope_id,sender_uid,sender_wallet_id,request_id,request_hash,
           conv_id,envelope_type,receiver_type,total_amount,total_count,
           remaining_amount,remaining_count,status,expires_ts,paid_ts)
          VALUES (101,10,1,'00000000-0000-4000-8000-000000000001',REPEAT('a',64),30,1,2,
                  {amount},{count},{amount},{count},1,9999999999999,1000);""")
        shares = ','.join(f'(101,{number},{amount // count + (number <= amount % count)})'
                          for number in range(1, count + 1))
        self.query('INSERT INTO red_envelope_share (envelope_id,share_no,amount) VALUES ' + shares + ';')

    def test_repeatable_initialization_preserves_funds_and_uses_chat(self):
        self.query("INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance) VALUES (1,10,1,'CNY',100);")
        self.sql(DDL, use_db=False)
        self.assertEqual(self.query('SELECT balance FROM wallet;'), [['100']])
        self.assertEqual(self.sql(DDL + '\nSELECT DATABASE();', use_db=False), [['chat']])
        self.assertEqual(self.query("""SELECT COUNT(*) FROM information_schema.TABLE_CONSTRAINTS
          WHERE CONSTRAINT_SCHEMA='chat' AND CONSTRAINT_TYPE IN ('CHECK','FOREIGN KEY');"""), [['0']])

    def test_wallet_identity_is_permanent_and_currency_specific(self):
        self.query("""INSERT INTO wallet (wallet_id,uid,asset_type,currency)
          VALUES (1,10,1,'CNY'),(2,10,1,'USD'),(3,10,2,'');
          UPDATE wallet SET status=0 WHERE wallet_id=1;""")
        self.query("INSERT INTO wallet (wallet_id,uid,asset_type,currency) VALUES (4,10,1,'CNY');", error=1062)
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet;'), [['3']])

    def test_send_request_uuid_is_unique_per_sender(self):
        self.create_envelope()
        statement = """INSERT INTO red_envelope
          (envelope_id,sender_uid,sender_wallet_id,request_id,request_hash,
           conv_id,envelope_type,receiver_type,total_amount,total_count,
           remaining_amount,remaining_count,expires_ts)
          VALUES ({id},{uid},1,'{request}',REPEAT('a',64),30,1,2,100,2,100,2,1000);"""
        self.query(statement.format(id=102, uid=10, request='00000000-0000-4000-8000-000000000001'), error=1062)
        self.query(statement.format(id=102, uid=10, request='00000000-0000-4000-8000-000000000002'))
        self.query(statement.format(id=103, uid=20, request='00000000-0000-4000-8000-000000000001'))
        self.assertEqual(self.query('SELECT COUNT(*) FROM red_envelope;'), [['3']])

    def test_request_keys_use_exact_bytes_and_reject_oversized_input(self):
        tables = {
            'red_envelope': ('envelope_id', 'sender_uid'),
            'wallet_withdrawal': ('withdrawal_id', 'uid'),
            'wallet_transfer': ('transfer_id', 'sender_uid'),
            'wallet_order': ('order_id', 'uid'),
            'wallet_payment': ('payment_id', 'order_id'),
            'wallet_payment_refund': ('refund_id', 'payment_id'),
        }
        for table, (primary_key, owner_key) in tables.items():
            with self.subTest(table=table):
                columns = self.query(f"""SELECT DATA_TYPE,CHARACTER_MAXIMUM_LENGTH,COLLATION_NAME
                  FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='chat'
                    AND TABLE_NAME='{table}' AND COLUMN_NAME='request_id';""")
                self.assertEqual(columns, [['varbinary', '36', 'NULL']])
                insert = f"INSERT INTO {table} ({primary_key},{owner_key},request_id) VALUES "
                request = str(UUID(int=1, version=4))
                self.query(insert + f"(1,10,'{request}');")
                self.query(insert + f"(2,10,'{request}');", error=1062)
                self.query(insert + f"(3,20,'{request}');")
                for oversized in [request + ' ', ' ' + request]:
                    self.query(insert + f"(4,10,'{oversized}');", error=1406)
                # Deliberately malformed keys exercise byte comparison only.
                # UUID validity belongs to the future API, not a SQL CHECK.
                self.query(insert + "(5,10,'W1'),(6,10,'W1 ');")
                self.assertEqual(self.query(f"""SELECT HEX(request_id) FROM {table}
                  WHERE {primary_key} IN (5,6) ORDER BY {primary_key};"""), [['5731'], ['573120']])

    def test_transfer_index_supports_per_wallet_in_transit_reconciliation(self):
        records = [
            (901, 10, 1, 1, 100),
            (902, 10, 1, 3, 50),
            (903, 10, 1, 2, 900),
            (904, 11, 2, 1, 500),
            (905, 10, 1, 4, 600),
        ]
        for transfer_id, sender_uid, wallet_id, status, amount in records:
            self.query(f"""INSERT INTO wallet_transfer
              (transfer_id,sender_uid,receiver_uid,sender_wallet_id,request_id,
               request_hash,amount,transfer_status,created_ts,expires_ts)
              VALUES ({transfer_id},{sender_uid},20,{wallet_id},'{UUID(int=transfer_id, version=4)}',
                REPEAT('a',64),{amount},{status},1000,{1000 + TRANSFER_VALIDITY_MS});""")
        query = '''SELECT SUM(amount) FROM wallet_transfer
          WHERE sender_wallet_id=1 AND transfer_status IN (1,3)'''
        self.assertEqual(self.query(query + ';'), [['150']])
        plan = self.query('EXPLAIN ' + query.replace(
            'FROM wallet_transfer', 'FROM wallet_transfer FORCE INDEX (idx_wallet_transfers)') + ';')[0]
        self.assertEqual(plan[4], 'range')
        self.assertEqual(plan[6], 'idx_wallet_transfers')
        # The range uses both the 8-byte wallet ID and 1-byte status.
        self.assertEqual(plan[7], '9')

    def test_whitelist_and_claim_uniqueness_do_not_depend_on_record_id(self):
        self.create_envelope()
        self.query('INSERT INTO red_envelope_receiver (envelope_id,receiver_uid) VALUES (101,20);')
        self.query('INSERT INTO red_envelope_receiver (envelope_id,receiver_uid) VALUES (101,20);', error=1062)
        self.query('''INSERT INTO red_envelope_claim
          (claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts)
          VALUES (201,101,1,20,2,50,1000);''')
        self.query('''INSERT INTO red_envelope_claim
          (claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts)
          VALUES (202,101,2,20,2,50,1001);''', error=1062)
        self.query('''INSERT INTO red_envelope_claim
          (claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts)
          VALUES (202,101,1,30,3,50,1001);''', error=1062)
        self.query('''INSERT INTO red_envelope_claim
          (claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts)
          VALUES (202,101,2,30,3,50,1001);''')

    def test_large_remaining_and_claim_amounts_do_not_truncate(self):
        amount = 5_000_000_000
        self.create_envelope(amount=amount, count=1)
        self.query(f'''INSERT INTO red_envelope_claim
          (claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts)
          VALUES (201,101,1,20,2,{amount},1000);''')
        self.assertEqual(self.query('''SELECT e.remaining_amount,c.amount
          FROM red_envelope e JOIN red_envelope_claim c USING(envelope_id);'''),
                         [[str(amount), str(amount)]])

    def test_preallocated_share_conflict_rolls_back_credit_and_rebuild_excludes_claimed(self):
        self.create_envelope()
        self.query("""INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance)
          VALUES (1,10,1,'CNY',900),(2,20,1,'CNY',0),(3,30,1,'CNY',0);""")
        self.assertEqual(self.query('''SELECT COUNT(*),SUM(amount) FROM red_envelope_share
          WHERE envelope_id=101;'''), [['2', '100']])
        self.query('INSERT INTO red_envelope_share (envelope_id,share_no,amount) VALUES (101,1,50);', error=1062)
        self.query('BEGIN;\n' + self.claim_statement() + '\nCOMMIT;')
        # A stale Redis snapshot offers share 1 to another user. A uniqueness
        # error must abort the whole transaction, including any tentative credit.
        self.query('''BEGIN;
          SELECT envelope_id FROM red_envelope WHERE envelope_id=101 FOR UPDATE;
          UPDATE red_envelope SET remaining_amount=0,remaining_count=0,status=2 WHERE envelope_id=101;
          UPDATE wallet SET balance=50,ver=1 WHERE wallet_id=3;
          INSERT INTO red_envelope_claim
            (claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts)
            VALUES (202,101,1,30,3,50,1200);''', error=1062)
        # The failed mysql client closes its uncommitted transaction.
        self.assertEqual(self.query('SELECT balance,ver FROM wallet WHERE wallet_id=3;'), [['0', '0']])
        self.assertEqual(self.query('SELECT remaining_amount,remaining_count,status FROM red_envelope;'),
                         [['50', '1', '1']])
        self.assertEqual(self.query('''SELECT s.share_no,s.amount FROM red_envelope_share s
          WHERE s.envelope_id=101 AND NOT EXISTS (
            SELECT 1 FROM red_envelope_claim c
            WHERE c.envelope_id=s.envelope_id AND c.share_no=s.share_no)
          ORDER BY s.share_no;'''), [['2', '50']])
        self.assertEqual(self.query('''SELECT c.amount,s.amount FROM red_envelope_claim c
          JOIN red_envelope_share s ON s.envelope_id=c.envelope_id AND s.share_no=c.share_no;'''),
                         [['50', '50']])

    def test_funding_failure_rolls_back_preallocated_shares_and_debit(self):
        self.query("""INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance)
          VALUES (1,10,1,'CNY',100);""")
        self.query('''BEGIN;
          INSERT INTO red_envelope
            (envelope_id,sender_uid,sender_wallet_id,request_id,total_amount,total_count,
             remaining_amount,remaining_count,status,expires_ts,paid_ts)
            VALUES (101,10,1,'00000000-0000-4000-8000-000000000001',100,2,100,2,1,9999999999999,1000);
          INSERT INTO red_envelope_share (envelope_id,share_no,amount) VALUES (101,1,50),(101,2,50);
          UPDATE wallet SET balance=balance-100,ver=ver+1 WHERE wallet_id=1;
          INSERT INTO red_envelope_share (envelope_id,share_no,amount) VALUES (101,1,50);''', error=1062)
        self.assertEqual(self.query('SELECT balance,ver FROM wallet;'), [['100', '0']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM red_envelope;'), [['0']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM red_envelope_share;'), [['0']])

    def test_refund_flow_allows_freeze_and_settlement_but_not_duplicate_action(self):
        statement = '''INSERT INTO wallet_flow
          (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,frozen_delta,
           balance_before,balance_after,frozen_before,frozen_after,wallet_ver,created_ts)
          VALUES ({id},1,5,701,{entry},{delta},{frozen},{before},{after},{frozen_before},{frozen_after},{ver},1000);'''
        self.query(statement.format(id=301, entry=1, delta=-50, frozen=50, before=50, after=0, frozen_before=0, frozen_after=50, ver=1))
        self.query(statement.format(id=302, entry=2, delta=0, frozen=-50, before=0, after=0, frozen_before=50, frozen_after=0, ver=2))
        self.query(statement.format(id=303, entry=2, delta=0, frozen=-50, before=0, after=0, frozen_before=50, frozen_after=0, ver=3), error=1062)
        self.query(statement.format(id=303, entry=4, delta=50, frozen=-50, before=0, after=50, frozen_before=50, frozen_after=0, ver=2), error=1062)
        self.assertEqual(self.query('SELECT balance_delta,frozen_delta FROM wallet_flow ORDER BY flow_id;'),
                         [['-50', '50'], ['0', '-50']])

    def refund_envelope(self, *, commit=True):
        session = self.session()
        session.execute('USE chat; BEGIN;')
        row = session.execute('''SELECT sender_wallet_id,remaining_amount,remaining_count,status
          FROM red_envelope WHERE envelope_id=101 FOR UPDATE;''')[0]
        wallet_id, amount, count, status = map(int, row)
        if status != 3:
            session.execute('ROLLBACK;')
            return False
        balance, frozen, version = map(int, session.execute(f"""SELECT balance,frozen_amount,ver
          FROM wallet WHERE wallet_id={wallet_id} FOR UPDATE;""")[0])
        session.execute(f"""UPDATE wallet SET balance=balance+{amount},ver=ver+1 WHERE wallet_id={wallet_id};
          INSERT INTO wallet_flow
            (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,frozen_delta,
             balance_before,balance_after,frozen_before,frozen_after,wallet_ver,created_ts)
            VALUES (303,{wallet_id},3,101,3,{amount},0,{balance},{balance + amount},
              {frozen},{frozen},{version + 1},2000);
          UPDATE red_envelope SET refunded_amount={amount},refunded_count={count},
            remaining_amount=0,remaining_count=0,status=4,finished_ts=2000
            WHERE envelope_id=101 AND status=3;
          INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload,created_ts)
            VALUES (803,3,101,JSON_OBJECT('envelope_id','101','refunded_amount',{amount}),2000);
          {'COMMIT' if commit else 'ROLLBACK'};""")
        return commit

    def test_refund_result_is_atomic_and_terminal_state_prevents_duplicate_credit(self):
        self.create_envelope()
        self.query("""INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance,ver)
          VALUES (1,10,1,'CNY',900,1);
          UPDATE red_envelope SET status=3,expires_ts=1500 WHERE envelope_id=101;""")
        self.assertFalse(self.refund_envelope(commit=False))
        self.assertEqual(self.query('SELECT balance,ver FROM wallet;'), [['900', '1']])
        self.assertEqual(self.query('''SELECT status,remaining_amount,remaining_count,refunded_amount,refunded_count
          FROM red_envelope;'''), [['3', '100', '2', '0', '0']])
        for table in ['wallet_flow', 'wallet_outbox']:
            self.assertEqual(self.query(f'SELECT COUNT(*) FROM {table};'), [['0']])
        self.assertTrue(self.refund_envelope())
        self.assertFalse(self.refund_envelope())
        self.assertEqual(self.query('SELECT balance,ver FROM wallet;'), [['1000', '2']])
        self.assertEqual(self.query('''SELECT status,remaining_amount,remaining_count,refunded_amount,refunded_count,finished_ts
          FROM red_envelope;'''), [['4', '0', '0', '100', '2', '2000']])
        self.assertEqual(self.query('SELECT biz_type,biz_id FROM wallet_flow;'), [['3', '101']])
        self.assertEqual(self.query('SELECT event_type,biz_id FROM wallet_outbox;'), [['3', '101']])
        self.assertEqual(self.query('''UPDATE red_envelope SET retry_count=retry_count+1,next_retry_ts=3000
          WHERE envelope_id=101 AND status=3; SELECT ROW_COUNT();'''), [['0']])
        self.assertEqual(self.query("""SELECT COUNT(*) FROM information_schema.TABLES
          WHERE TABLE_SCHEMA='chat' AND TABLE_NAME='red_envelope_refund';"""), [['0']])

    def test_payment_attempts_unknown_channel_ids_and_partial_refunds(self):
        self.query("""INSERT INTO wallet_payment
          (payment_id,order_id,request_id,pay_channel,merchant_id,currency,amount)
          VALUES (501,601,'00000000-0000-4000-8000-000000000003',2,'m1','CNY',100),(502,601,'00000000-0000-4000-8000-000000000004',2,'m1','CNY',100);
          UPDATE wallet_payment SET channel_trade_no='Trade-A',status=2 WHERE payment_id=501;""")
        self.query("""INSERT INTO wallet_payment
          (payment_id,order_id,request_id,pay_channel,merchant_id,currency,amount)
          VALUES (503,601,'00000000-0000-4000-8000-000000000003',2,'m1','CNY',100);""", error=1062)
        self.query("UPDATE wallet_payment SET channel_trade_no='Trade-A' WHERE payment_id=502;", error=1062)
        self.query("UPDATE wallet_payment SET channel_trade_no='trade-a' WHERE payment_id=502;")
        refund = """INSERT INTO wallet_payment_refund
          (refund_id,payment_id,pay_channel,merchant_id,request_id,refund_type,wallet_id,amount,channel_refund_no)
          VALUES ({id},501,2,'m1','{request}',1,1,20,{channel});"""
        self.query(refund.format(id=701, request='00000000-0000-4000-8000-000000000005', channel='NULL'))
        self.query(refund.format(id=702, request='00000000-0000-4000-8000-000000000006', channel='NULL'))
        self.query(refund.format(id=703, request='00000000-0000-4000-8000-000000000005', channel='NULL'), error=1062)
        self.query("UPDATE wallet_payment_refund SET channel_refund_no='Refund-A' WHERE refund_id=701;")
        self.query("UPDATE wallet_payment_refund SET channel_refund_no='Refund-A' WHERE refund_id=702;", error=1062)

    def test_abnormal_payment_refund_keeps_reservation_until_confirmed_outcome(self):
        for wallet_id, final_status in [(1, 2), (2, 3)]:
            with self.subTest(final_status=final_status):
                uid = wallet_id * 10
                order_id = 600 + wallet_id
                payment_id = 500 + wallet_id
                refund_id = 700 + wallet_id
                self.query(f"""INSERT INTO wallet
                  (wallet_id,uid,asset_type,currency,balance,frozen_amount,ver)
                  VALUES ({wallet_id},{uid},1,'CNY',80,20,1);
                  INSERT INTO wallet_order
                    (order_id,uid,request_id,request_hash,order_type,wallet_id,currency,
                     total_amount,payable_amount,paid_amount,paid_payment_id,status)
                    VALUES ({order_id},{uid},'{UUID(int=order_id, version=4)}',REPEAT('a',64),
                      1,{wallet_id},'CNY',100,100,100,{payment_id},1);
                  INSERT INTO wallet_payment
                    (payment_id,order_id,request_id,pay_channel,merchant_id,currency,amount,paid_amount,status)
                    VALUES ({payment_id},{order_id},'{UUID(int=payment_id, version=4)}',2,'m1','CNY',100,100,2);
                  INSERT INTO wallet_payment_refund
                    (refund_id,payment_id,pay_channel,merchant_id,request_id,refund_type,
                     wallet_id,amount,status,channel_status)
                    VALUES ({refund_id},{payment_id},2,'m1','{UUID(int=refund_id, version=4)}',
                      1,{wallet_id},20,4,'ABNORMAL');""")
                remaining = f'''SELECT p.paid_amount-COALESCE(SUM(r.amount),0)
                  FROM wallet_payment p LEFT JOIN wallet_payment_refund r
                    ON r.payment_id=p.payment_id AND r.status IN (0,1,2,4)
                  WHERE p.payment_id={payment_id} GROUP BY p.payment_id;'''
                self.assertEqual(self.query(remaining), [['80']])
                self.assertEqual(self.query(f'''SELECT balance,frozen_amount FROM wallet
                  WHERE wallet_id={wallet_id};'''), [['80', '20']])
                self.assertEqual(self.query(f'''SELECT COUNT(*) FROM wallet_payment_refund
                  WHERE refund_id={refund_id} AND status IN (0,1) AND next_query_ts<=1000;'''), [['0']])
                self.assertEqual(self.query(f"""UPDATE wallet_payment_refund SET status=1,channel_status='PROCESSING'
                  WHERE refund_id={refund_id} AND status IN (0,1); SELECT ROW_COUNT();"""), [['0']])
                entry = 2 if final_status == 2 else 4
                balance_delta = 0 if final_status == 2 else 20
                channel_status = 'SUCCESS' if final_status == 2 else 'CLOSED'
                self.query(f"""BEGIN;
                  SELECT order_id FROM wallet_order WHERE order_id={order_id} FOR UPDATE;
                  SELECT payment_id FROM wallet_payment WHERE payment_id={payment_id} FOR UPDATE;
                  SELECT refund_id FROM wallet_payment_refund WHERE refund_id={refund_id} FOR UPDATE;
                  SELECT wallet_id FROM wallet WHERE wallet_id={wallet_id} FOR UPDATE;
                  UPDATE wallet_payment_refund SET status={final_status},channel_status='{channel_status}',
                    refunded_ts={2000 if final_status == 2 else 0}
                    WHERE refund_id={refund_id} AND status=4;
                  UPDATE wallet SET balance=balance+{balance_delta},frozen_amount=frozen_amount-20,ver=2
                    WHERE wallet_id={wallet_id};
                  INSERT INTO wallet_flow
                    (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,frozen_delta,
                     balance_before,balance_after,frozen_before,frozen_after,wallet_ver)
                    VALUES ({refund_id + 1000},{wallet_id},5,{refund_id},{entry},{balance_delta},-20,
                      80,{80 + balance_delta},20,0,2);
                  UPDATE wallet_order SET refunded_amount=20,status=3
                    WHERE order_id={order_id} AND paid_payment_id={payment_id} AND {final_status}=2;
                  COMMIT;""")
                self.assertEqual(self.query(f'''SELECT balance,frozen_amount,ver FROM wallet
                  WHERE wallet_id={wallet_id};'''), [[str(80 + balance_delta), '0', '2']])
                self.assertEqual(self.query(remaining), [['80' if final_status == 2 else '100']])
                self.assertEqual(self.query(f'''SELECT refunded_amount FROM wallet_order
                  WHERE order_id={order_id};'''), [['20' if final_status == 2 else '0']])
                self.assertEqual(self.query(f'''UPDATE wallet_payment_refund SET status={final_status}
                  WHERE refund_id={refund_id} AND status=4; SELECT ROW_COUNT();'''), [['0']])
                self.assertEqual(self.query(f'''SELECT COUNT(*) FROM wallet_flow
                  WHERE wallet_id={wallet_id} AND biz_type=5 AND biz_id={refund_id};'''), [['1']])

    def test_aborted_claim_rolls_back_balances_remaining_and_flows(self):
        self.create_envelope()
        self.query("""INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance)
          VALUES (1,10,1,'CNY',900),(2,20,1,'CNY',0);""")
        # Simulate the caller abandoning a claim before commit.
        session = self.session()
        session.execute('''USE chat; BEGIN;
          SELECT envelope_id FROM red_envelope WHERE envelope_id=101 FOR UPDATE;
          UPDATE red_envelope SET remaining_amount=50,remaining_count=1 WHERE envelope_id=101;
          UPDATE wallet SET balance=50,ver=1 WHERE wallet_id=2;
          INSERT INTO wallet_flow
            (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,frozen_delta,
             balance_before,balance_after,frozen_before,frozen_after,wallet_ver,created_ts)
            VALUES (301,2,2,201,3,50,0,0,50,0,0,1,1000);
          INSERT INTO red_envelope_claim
            (claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts)
            VALUES (201,101,1,20,2,50,1000);
          INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload,created_ts)
            VALUES (801,2,201,JSON_OBJECT('envelope_id','101','claim_id','201'),1000);''')
        # Explicit rollback also models service errors before commit.
        session.execute('ROLLBACK;')
        self.assertEqual(self.query('SELECT balance,frozen_amount,ver FROM wallet ORDER BY wallet_id;'),
                         [['900', '0', '0'], ['0', '0', '0']])
        self.assertEqual(self.query('SELECT remaining_amount,remaining_count FROM red_envelope;'), [['100', '2']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM red_envelope_claim;'), [['0']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet_flow;'), [['0']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet_outbox;'), [['0']])

    def test_funding_claim_and_expiry_refund_conserve_wallet_and_in_transit_funds(self):
        self.query("""INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance)
          VALUES (1,10,1,'CNY',1000),(2,20,1,'CNY',0);""")

        def assert_conservation():
            self.assertEqual(self.query('''SELECT
              (SELECT SUM(balance+frozen_amount) FROM wallet)
              +(SELECT SUM(remaining_amount) FROM red_envelope);'''), [['1000']])

        self.query('''BEGIN;
          INSERT INTO red_envelope
            (envelope_id,sender_uid,sender_wallet_id,request_id,request_hash,
             conv_id,envelope_type,receiver_type,total_amount,total_count,expires_ts)
            VALUES (101,10,1,'00000000-0000-4000-8000-000000000001',REPEAT('a',64),30,1,2,100,2,9999999999999);
          INSERT INTO red_envelope_share (envelope_id,share_no,amount) VALUES (101,1,50),(101,2,50);
          SELECT envelope_id FROM red_envelope WHERE envelope_id=101 FOR UPDATE;
          SELECT wallet_id FROM wallet WHERE wallet_id=1 FOR UPDATE;
          UPDATE wallet SET balance=balance-100,ver=ver+1 WHERE wallet_id=1 AND balance>=100;
          UPDATE red_envelope SET remaining_amount=100,remaining_count=2,status=1,paid_ts=1000 WHERE envelope_id=101 AND status=0;
          INSERT INTO wallet_flow
            (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,frozen_delta,
             balance_before,balance_after,frozen_before,frozen_after,wallet_ver,created_ts)
            VALUES (301,1,1,101,5,-100,0,1000,900,0,0,1,1000);
          INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload,created_ts)
            VALUES (801,1,101,JSON_OBJECT('envelope_id','101'),1000);
          COMMIT;''')
        assert_conservation()
        self.query('BEGIN;\n' + self.claim_statement() + '\nCOMMIT;')
        assert_conservation()
        self.query('''BEGIN;
          SELECT envelope_id FROM red_envelope WHERE envelope_id=101 FOR UPDATE;
          UPDATE red_envelope SET expires_ts=1500,status=3
            WHERE envelope_id=101 AND status=1;
          COMMIT;''')
        assert_conservation()
        self.assertTrue(self.refund_envelope())
        assert_conservation()
        self.assertEqual(self.query('SELECT balance,frozen_amount FROM wallet ORDER BY wallet_id;'),
                         [['950', '0'], ['50', '0']])
        self.assertEqual(self.query('''SELECT e.total_amount,
          (SELECT SUM(c.amount) FROM red_envelope_claim c WHERE c.envelope_id=e.envelope_id)
          +e.refunded_amount
          +e.remaining_amount FROM red_envelope e;'''), [['100', '100']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet_outbox;'), [['3']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet_flow WHERE wallet_id=1 AND biz_type=2;'), [['0']])

    @staticmethod
    def claim_statement():
        return '''SELECT envelope_id FROM red_envelope WHERE envelope_id=101 FOR UPDATE;
          SELECT wallet_id FROM wallet WHERE wallet_id=2 FOR UPDATE;
          UPDATE red_envelope SET remaining_amount=remaining_amount-50,remaining_count=remaining_count-1
            WHERE envelope_id=101 AND status=1 AND remaining_amount>=50 AND remaining_count>0
              AND expires_ts>UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000;
          UPDATE wallet SET balance=balance+50,ver=ver+1 WHERE wallet_id=2;
          INSERT INTO red_envelope_claim
            (claim_id,envelope_id,share_no,receiver_uid,receiver_wallet_id,amount,claimed_ts)
            VALUES (201,101,1,20,2,50,1100);
          INSERT INTO wallet_flow
            (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,frozen_delta,
             balance_before,balance_after,frozen_before,frozen_after,wallet_ver,created_ts)
            VALUES (302,2,2,201,3,50,0,0,50,0,0,1,1100);
          INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload,created_ts)
            VALUES (802,2,201,JSON_OBJECT('envelope_id','101','claim_id','201'),1100);'''

    def test_claim_can_commit_while_sender_wallet_is_locked_elsewhere(self):
        self.create_envelope()
        self.query("""INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance)
          VALUES (1,10,1,'CNY',900),(2,20,1,'CNY',0);""")
        sender, claimant = self.session(), self.session()
        sender.execute('USE chat; BEGIN; SELECT wallet_id FROM wallet WHERE wallet_id=1 FOR UPDATE;')
        try:
            claimant.execute('USE chat; SET SESSION innodb_lock_wait_timeout=1; BEGIN;'
                             + self.claim_statement() + ' COMMIT;')
            self.assertEqual(self.query('SELECT balance,frozen_amount FROM wallet WHERE wallet_id=1;'), [['900', '0']])
            self.assertEqual(self.query('SELECT balance FROM wallet WHERE wallet_id=2;'), [['50']])
        finally:
            sender.execute('ROLLBACK;')

    def test_outbox_business_uniqueness_and_stale_lease_cannot_ack(self):
        self.query('''INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload,created_ts)
          VALUES (801,2,201,JSON_OBJECT('envelope_id','101','claim_id','201'),1000);''')
        self.query('''INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload,created_ts)
          VALUES (802,2,201,JSON_OBJECT('envelope_id','101','claim_id','201'),1000);''', error=1062)
        old_token, new_token = '11' * 16, '22' * 16
        self.query(f"""UPDATE wallet_outbox SET claim_token=UNHEX('{old_token}'),available_ts=2000,attempts=1
          WHERE event_id=801 AND delivery_status=0 AND available_ts<=1000;
          UPDATE wallet_outbox SET claim_token=UNHEX('{new_token}'),available_ts=4000,attempts=2
          WHERE event_id=801 AND delivery_status=0 AND available_ts<=3000;""")
        self.assertEqual(self.query(f"""UPDATE wallet_outbox SET delivery_status=1,acked_ts=3001
          WHERE event_id=801 AND delivery_status=0 AND claim_token=UNHEX('{old_token}');
          SELECT ROW_COUNT();"""), [['0']])
        self.assertEqual(self.query(f"""UPDATE wallet_outbox SET delivery_status=1,acked_ts=3002
          WHERE event_id=801 AND delivery_status=0 AND claim_token=UNHEX('{new_token}');
          SELECT ROW_COUNT();"""), [['1']])

    def test_simulated_recharge_commits_order_payment_balance_flow_and_event(self):
        self.query("INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance) VALUES (1,10,1,'CNY',1000);")
        self.query("""BEGIN;
          INSERT INTO wallet_order
            (order_id,uid,request_id,request_hash,order_type,wallet_id,currency,
             total_amount,payable_amount,paid_amount,paid_payment_id,status)
            VALUES (601,10,'00000000-0000-4000-8000-000000000007',REPEAT('a',64),1,1,'CNY',100,100,100,501,1);
          INSERT INTO wallet_payment
            (payment_id,order_id,request_id,pay_channel,merchant_id,currency,amount,paid_amount,status)
            VALUES (501,601,'00000000-0000-4000-8000-000000000008',5,'test','CNY',100,100,2);
          SELECT wallet_id FROM wallet WHERE wallet_id=1 FOR UPDATE;
          UPDATE wallet SET balance=balance+100,ver=1 WHERE wallet_id=1;
          INSERT INTO wallet_flow
            (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,
             balance_before,balance_after,wallet_ver)
            VALUES (301,1,4,501,3,100,1000,1100,1);
          INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload)
            VALUES (801,4,501,JSON_OBJECT('order_id','601','payment_id','501'));
          COMMIT;""")
        self.assertEqual(self.query('SELECT balance,ver FROM wallet;'), [['1100', '1']])
        self.assertEqual(self.query('SELECT pay_channel,status FROM wallet_payment;'), [['5', '2']])
        self.query("""INSERT INTO wallet_order
          (order_id,uid,request_id,request_hash) VALUES (602,10,'00000000-0000-4000-8000-000000000007',REPEAT('a',64));""", error=1062)
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet_flow;'), [['1']])
        self.assertEqual(self.query('SELECT event_type,biz_id FROM wallet_outbox;'), [['4', '501']])

    def test_simulated_withdrawal_rollback_and_request_uniqueness(self):
        self.query("INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance) VALUES (1,10,1,'CNY',1000);")
        statement = """BEGIN;
          INSERT INTO wallet_withdrawal (withdrawal_id,uid,wallet_id,request_id,request_hash,amount)
            VALUES (701,10,1,'00000000-0000-4000-8000-000000000009',REPEAT('a',64),100);
          SELECT wallet_id FROM wallet WHERE wallet_id=1 FOR UPDATE;
          UPDATE wallet SET balance=balance-100,ver=1 WHERE wallet_id=1 AND balance>=100;
          INSERT INTO wallet_flow
            (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,
             balance_before,balance_after,wallet_ver)
            VALUES (301,1,7,701,5,-100,1000,900,1);
          INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload)
            VALUES (801,5,701,JSON_OBJECT('withdrawal_id','701'));
          {end};"""
        self.query(statement.format(end='ROLLBACK'))
        self.assertEqual(self.query('SELECT balance,ver FROM wallet;'), [['1000', '0']])
        for table in ['wallet_withdrawal', 'wallet_flow', 'wallet_outbox']:
            self.assertEqual(self.query(f'SELECT COUNT(*) FROM {table};'), [['0']])
        self.query(statement.format(end='COMMIT'))
        self.assertEqual(self.query('SELECT balance,ver FROM wallet;'), [['900', '1']])
        self.query("""INSERT INTO wallet_withdrawal
          (withdrawal_id,uid,wallet_id,request_id,request_hash,amount)
          VALUES (702,10,1,'00000000-0000-4000-8000-000000000009',REPEAT('a',64),100);""", error=1062)
        self.query("""INSERT INTO wallet_flow
          (flow_id,wallet_id,biz_type,biz_id,entry_type,wallet_ver)
          VALUES (302,1,7,701,5,2);""", error=1062)

    def fund_transfer(self, transfer_id=901, *, commit=True):
        self.query(f"""BEGIN;
          SET @transfer_created_ts=CAST(UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000 AS UNSIGNED);
          INSERT INTO wallet_transfer
            (transfer_id,sender_uid,receiver_uid,sender_wallet_id,request_id,request_hash,
             conv_id,amount,created_ts,expires_ts)
            VALUES ({transfer_id},10,20,1,'{UUID(int=transfer_id, version=4)}',REPEAT('a',64),30,100,@transfer_created_ts,@transfer_created_ts+{TRANSFER_VALIDITY_MS});
          SELECT wallet_id FROM wallet WHERE wallet_id=1 FOR UPDATE;
          UPDATE wallet SET balance=balance-100,ver=ver+1 WHERE wallet_id=1 AND balance>=100;
          INSERT INTO wallet_flow
            (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,
             balance_before,balance_after,frozen_before,frozen_after,wallet_ver)
            SELECT {transfer_id + 1000},wallet_id,8,{transfer_id},5,-100,
              balance+100,balance,frozen_amount,frozen_amount,ver FROM wallet WHERE wallet_id=1;
          INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload)
            VALUES ({transfer_id + 2000},6,{transfer_id},JSON_OBJECT('transfer_id','{transfer_id}'));
          {'COMMIT' if commit else 'ROLLBACK'};""")

    def assert_transfer_conservation(self):
        self.assertEqual(self.query('''SELECT
          (SELECT SUM(balance+frozen_amount) FROM wallet)
          +COALESCE((SELECT SUM(amount) FROM wallet_transfer WHERE transfer_status IN (1,3)),0);'''), [['1000']])

    def test_transfer_receive_and_return_conserve_funds(self):
        self.query("""INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance)
          VALUES (1,10,1,'CNY',1000),(2,20,1,'CNY',0);""")
        self.fund_transfer()
        self.assert_transfer_conservation()
        self.assertEqual(self.query('SELECT receiver_wallet_id,transfer_status FROM wallet_transfer;'), [['0', '1']])
        self.query('''BEGIN;
          SELECT transfer_id FROM wallet_transfer WHERE transfer_id=901 FOR UPDATE;
          SELECT wallet_id FROM wallet WHERE wallet_id=2 FOR UPDATE;
          UPDATE wallet_transfer SET transfer_status=2,receiver_wallet_id=2,received_ts=UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000
            WHERE transfer_id=901 AND receiver_uid=20 AND transfer_status=1
              AND expires_ts>UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000;
          UPDATE wallet SET balance=balance+100,ver=1 WHERE wallet_id=2;
          INSERT INTO wallet_flow
            (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,
             balance_before,balance_after,wallet_ver)
            VALUES (3901,2,9,901,3,100,0,100,1);
          INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload)
            VALUES (4901,7,901,JSON_OBJECT('transfer_id','901'));
          COMMIT;''')
        self.assert_transfer_conservation()
        self.assertEqual(self.query('''UPDATE wallet_transfer SET transfer_status=3
          WHERE transfer_id=901 AND transfer_status=1; SELECT ROW_COUNT();'''), [['0']])
        self.fund_transfer(902)
        self.assert_transfer_conservation()
        self.query('''UPDATE wallet_transfer SET transfer_status=3,refund_type=1,
            refund_requested_ts=UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000
          WHERE transfer_id=902 AND receiver_uid=20 AND transfer_status=1
            AND expires_ts>UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000;''')
        self.assert_transfer_conservation()
        self.query('''BEGIN;
          SELECT transfer_id FROM wallet_transfer WHERE transfer_id=902 FOR UPDATE;
          SELECT wallet_id FROM wallet WHERE wallet_id=1 FOR UPDATE;
          UPDATE wallet SET balance=balance+100,ver=ver+1 WHERE wallet_id=1;
          INSERT INTO wallet_flow
            (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,
             balance_before,balance_after,wallet_ver)
            VALUES (3902,1,10,902,3,100,800,900,3);
          UPDATE wallet_transfer SET transfer_status=4,refunded_ts=UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000
            WHERE transfer_id=902 AND transfer_status=3;
          INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload)
            VALUES (4902,8,902,JSON_OBJECT('transfer_id','902'));
          COMMIT;''')
        self.assert_transfer_conservation()
        self.assertEqual(self.query('SELECT balance,frozen_amount FROM wallet ORDER BY wallet_id;'),
                         [['900', '0'], ['100', '0']])
        self.assertEqual(self.query('SELECT transfer_status FROM wallet_transfer ORDER BY transfer_id;'), [['2'], ['4']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet_outbox;'), [['4']])
        self.assertEqual(self.query('''UPDATE wallet_transfer SET transfer_status=4
          WHERE transfer_id=902 AND transfer_status=3; SELECT ROW_COUNT();'''), [['0']])

    def test_transfer_rollback_preserves_balance_and_business_facts(self):
        self.query("INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance) VALUES (1,10,1,'CNY',1000);")
        self.fund_transfer(commit=False)
        self.assertEqual(self.query('SELECT balance,ver FROM wallet;'), [['1000', '0']])
        for table in ['wallet_transfer', 'wallet_flow', 'wallet_outbox']:
            self.assertEqual(self.query(f'SELECT COUNT(*) FROM {table};'), [['0']])

    def test_transfer_receive_and_receiver_refund_race(self):
        self.query("INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance) VALUES (1,10,1,'CNY',1000);")
        self.fund_transfer()
        receiver, refund = self.session(), self.session()
        receiver.execute('USE chat; BEGIN; SELECT transfer_id FROM wallet_transfer WHERE transfer_id=901 FOR UPDATE;')
        refund.execute('USE chat; BEGIN;')
        with ThreadPoolExecutor(max_workers=1) as pool:
            waiting = pool.submit(refund.execute, '''UPDATE wallet_transfer
              SET transfer_status=3,refund_type=1,refund_requested_ts=UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000
              WHERE transfer_id=901 AND receiver_uid=20 AND transfer_status=1
                AND expires_ts>UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000; SELECT ROW_COUNT();''')
            try:
                self.assertEqual(receiver.execute('''UPDATE wallet_transfer SET transfer_status=2
                  WHERE transfer_id=901 AND receiver_uid=20 AND transfer_status=1
                    AND expires_ts>UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000; SELECT ROW_COUNT();'''), [['1']])
            finally:
                receiver.execute('COMMIT;')
            self.assertEqual(waiting.result(timeout=15), [['0']])
        refund.execute('COMMIT;')
        self.assertEqual(self.query('SELECT transfer_status,refund_type,refund_requested_ts FROM wallet_transfer;'), [['2', '0', '0']])

    def test_transfer_refund_requires_receiver_and_preserves_original_request(self):
        self.query("INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance) VALUES (1,10,1,'CNY',1000);")
        self.fund_transfer()
        for actor in [10, 30]:
            self.assertEqual(self.query(f"""UPDATE wallet_transfer
              SET transfer_status=3,refund_type=1,refund_requested_ts=UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000
              WHERE transfer_id=901 AND receiver_uid={actor} AND transfer_status=1
                AND expires_ts>UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000; SELECT ROW_COUNT();"""), [['0']])
        self.assertEqual(self.query('''UPDATE wallet_transfer
          SET transfer_status=3,refund_type=1,refund_requested_ts=UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000
          WHERE transfer_id=901 AND receiver_uid=20 AND transfer_status=1
            AND expires_ts>UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000; SELECT ROW_COUNT();'''), [['1']])
        original = self.query('SELECT refund_type,refund_requested_ts FROM wallet_transfer;')
        deadline = int(self.query('SELECT expires_ts FROM wallet_transfer;')[0][0])
        self.assertEqual(self.query(f"""UPDATE wallet_transfer SET transfer_status=3,refund_type=2,refund_requested_ts={deadline}
          WHERE transfer_id=901 AND transfer_status=1 AND expires_ts<={deadline}; SELECT ROW_COUNT();"""), [['0']])
        self.assertEqual(self.query('''UPDATE wallet_transfer SET transfer_status=2
          WHERE transfer_id=901 AND receiver_uid=20 AND transfer_status=1; SELECT ROW_COUNT();'''), [['0']])
        self.assertEqual(self.query('SELECT refund_type,refund_requested_ts FROM wallet_transfer;'), original)
        self.assertEqual(original[0][0], '1')
        self.assertGreater(int(original[0][1]), 0)
        self.assertEqual(self.query('SELECT balance,ver FROM wallet;'), [['900', '1']])
        self.assert_transfer_conservation()

    def test_transfer_timeout_refund_at_deadline_and_duplicate_triggers(self):
        self.query("INSERT INTO wallet (wallet_id,uid,asset_type,currency,balance) VALUES (1,10,1,'CNY',1000);")
        self.fund_transfer()
        self.assertEqual(self.query('SELECT expires_ts-created_ts FROM wallet_transfer;'), [[str(TRANSFER_VALIDITY_MS)]])
        deadline = int(self.query('SELECT expires_ts FROM wallet_transfer;')[0][0])
        # Inject the trusted current time at exactly the stored deadline.
        self.assertEqual(self.query(f"""UPDATE wallet_transfer SET transfer_status=2
          WHERE transfer_id=901 AND receiver_uid=20 AND transfer_status=1
            AND expires_ts>{deadline}; SELECT ROW_COUNT();"""), [['0']])
        self.assertEqual(self.query(f"""UPDATE wallet_transfer SET transfer_status=3,refund_type=1,refund_requested_ts={deadline}
          WHERE transfer_id=901 AND receiver_uid=20 AND transfer_status=1
            AND expires_ts>{deadline}; SELECT ROW_COUNT();"""), [['0']])
        self.assertEqual(self.query(f"""UPDATE wallet_transfer SET transfer_status=3,refund_type=2,refund_requested_ts={deadline}
          WHERE transfer_id=901 AND transfer_status=1 AND expires_ts<={deadline}; SELECT ROW_COUNT();"""), [['1']])
        self.assertEqual(self.query(f"""UPDATE wallet_transfer SET transfer_status=3,refund_type=2,refund_requested_ts={deadline + 1000}
          WHERE transfer_id=901 AND transfer_status=1 AND expires_ts<={deadline + 1000}; SELECT ROW_COUNT();"""), [['0']])
        self.assertEqual(self.query('SELECT refund_type,refund_requested_ts FROM wallet_transfer;'), [['2', str(deadline)]])
        self.assert_transfer_conservation()
        self.query(f"""BEGIN;
          SELECT transfer_id FROM wallet_transfer WHERE transfer_id=901 FOR UPDATE;
          SELECT wallet_id FROM wallet WHERE wallet_id=1 FOR UPDATE;
          UPDATE wallet SET balance=balance+100,ver=2 WHERE wallet_id=1;
          INSERT INTO wallet_flow
            (flow_id,wallet_id,biz_type,biz_id,entry_type,balance_delta,balance_before,balance_after,wallet_ver)
            VALUES (3901,1,10,901,3,100,900,1000,2);
          UPDATE wallet_transfer SET transfer_status=4,refunded_ts={deadline + 1000}
            WHERE transfer_id=901 AND transfer_status=3 AND refund_type=2;
          INSERT INTO wallet_outbox (event_id,event_type,biz_id,payload)
            VALUES (4901,8,901,JSON_OBJECT('transfer_id','901','refund_type',2));
          COMMIT;""")
        self.assert_transfer_conservation()
        self.assertEqual(self.query('SELECT balance,ver FROM wallet;'), [['1000', '2']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet_flow WHERE biz_type=10;'), [['1']])
        self.assertEqual(self.query('SELECT COUNT(*) FROM wallet_outbox WHERE event_type=8;'), [['1']])

    def test_last_share_row_lock_serializes_claimants(self):
        self.create_envelope(amount=50, count=1)
        first, second = self.session(), self.session()
        first.execute('USE chat; BEGIN; SELECT envelope_id FROM red_envelope WHERE envelope_id=101 FOR UPDATE;')
        second.execute('USE chat; BEGIN;')
        update = '''UPDATE red_envelope SET remaining_amount=0,remaining_count=0,status=2
          WHERE envelope_id=101 AND status=1 AND remaining_count=1
            AND expires_ts>UNIX_TIMESTAMP(CURRENT_TIMESTAMP(3))*1000;
          SELECT ROW_COUNT();'''
        with ThreadPoolExecutor(max_workers=1) as pool:
            waiting = pool.submit(second.execute, update)
            try:
                self.assertEqual(first.execute(update), [['1']])
            finally:
                first.execute('COMMIT;')
            self.assertEqual(waiting.result(timeout=15), [['0']])
        second.execute('COMMIT;')
        self.assertEqual(self.query('SELECT remaining_amount,remaining_count,status FROM red_envelope;'), [['0', '0', '2']])

    def test_last_claim_and_expiry_refund_cannot_consume_the_same_funds(self):
        self.create_envelope(amount=50, count=1)
        self.query('UPDATE red_envelope SET expires_ts=2000 WHERE envelope_id=101;')
        claim, refund = self.session(), self.session()
        claim.execute('USE chat; BEGIN; SELECT envelope_id FROM red_envelope WHERE envelope_id=101 FOR UPDATE;')
        refund.execute('USE chat; BEGIN;')
        with ThreadPoolExecutor(max_workers=1) as pool:
            # Fixed trusted times exercise the expiry boundary without sleeping.
            waiting = pool.submit(refund.execute, '''UPDATE red_envelope SET status=3
              WHERE envelope_id=101 AND status=1 AND expires_ts<=2000
                AND remaining_amount>0 AND remaining_count>0;
              SELECT ROW_COUNT();''')
            try:
                self.assertEqual(claim.execute('''UPDATE red_envelope
                  SET remaining_amount=0,remaining_count=0,status=2,finished_ts=1999
                  WHERE envelope_id=101 AND status=1 AND expires_ts>1999
                    AND remaining_amount=50 AND remaining_count=1;
                  SELECT ROW_COUNT();'''), [['1']])
            finally:
                claim.execute('COMMIT;')
            self.assertEqual(waiting.result(timeout=15), [['0']])
        refund.execute('COMMIT;')
        self.assertEqual(self.query('SELECT refunded_amount,refunded_count FROM red_envelope;'), [['0', '0']])
        self.assertEqual(self.query('SELECT remaining_amount,remaining_count,status FROM red_envelope;'), [['0', '0', '2']])
