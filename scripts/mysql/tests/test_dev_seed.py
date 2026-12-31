"""Verify the development fixture's relationships and synchronization watermarks."""
from pathlib import Path

from mysql_test_support import MysqlTestCase

CURRENT = Path(__file__).resolve().parents[1]


class DevSeedTest(MysqlTestCase):
    def setUp(self):
        self.sql('DROP DATABASE IF EXISTS chat; DROP DATABASE IF EXISTS message;', use_db=False)
        for name in ('schema_user.sql', 'schema_conversation.sql', 'schema_friend.sql',
                     'schema_group.sql', 'schema_user_list.sql', 'schema_message.sql',
                     'schema_message_relation.sql', 'seed_dev.sql'):
            self.sql((CURRENT / name).read_text(), use_db=False)

    def test_complete_first_user_friend_graph(self):
        self.assertEqual(self.sql('''SELECT COUNT(*),MIN(phone),MAX(phone),
          SUM(password_hash=MD5('12345678') AND country_code='+86') FROM chat.user_account;'''),
                         [['100001', '13000000001', '13000100001', '100001']])
        self.assertEqual(self.sql('''SELECT account_id FROM chat.user_account
          WHERE phone IN ('13000000001','13000100001') ORDER BY phone;'''),
                         [['dev00001'], ['dev100001']])
        for table, count in (('user_profile', 100001), ('user_config', 100001),
                             ('friend', 200000), ('friend_request', 100000),
                             ('conversation', 100000), ('conversation_member', 200000),
                             ('user_conversation', 200000), ('user_list_state', 200002),
                             ('user_session', 0)):
            self.assertEqual(self.sql(f'SELECT COUNT(*) FROM chat.{table};'), [[str(count)]])
        self.assertEqual(self.sql('''SELECT COUNT(*),COUNT(DISTINCT ver),MIN(ver),MAX(ver)
          FROM chat.friend WHERE uid=(SELECT uid FROM chat.user_account WHERE phone='13000000001');'''),
                         [['100000', '100000', '1', '100000']])
        self.assertEqual(self.sql('''SELECT COUNT(*) FROM chat.friend f
          JOIN chat.friend reverse_friend ON reverse_friend.uid=f.friend_uid
            AND reverse_friend.friend_uid=f.uid AND reverse_friend.conv_id=f.conv_id
          JOIN chat.user_account a ON a.uid=f.uid
          JOIN chat.user_profile p ON p.uid=f.friend_uid
          JOIN chat.user_config cfg ON cfg.uid=f.friend_uid
          JOIN chat.conversation c ON c.conv_id=f.conv_id AND c.conv_type=1
            AND c.private_uid_low=LEAST(f.uid,f.friend_uid)
            AND c.private_uid_high=GREATEST(f.uid,f.friend_uid)
            AND c.member_count=2 AND c.member_ver=1
          JOIN chat.conversation_member m ON m.conv_id=f.conv_id AND m.member_uid=f.uid
            AND m.member_status=0 AND m.member_ver=c.member_ver
          JOIN chat.user_conversation u ON u.conv_id=f.conv_id AND u.uid=f.uid
            AND u.remark=f.remark AND u.conv_type=c.conv_type AND u.state_ver=1
          JOIN chat.user_list_state s ON s.uid=f.uid AND s.list_type=1 AND s.ver>=f.ver
          WHERE f.deleted_ts=0 AND f.uid<>f.friend_uid;'''), [['200000']])
        self.assertEqual(self.sql('''SELECT COUNT(*) FROM chat.user_list_state s
          WHERE s.list_type=1 AND s.ver<>(SELECT MAX(f.ver) FROM chat.friend f WHERE f.uid=s.uid);'''),
                         [['0']])
        self.assertEqual(self.sql('''SELECT COUNT(*) FROM chat.friend_request r
          JOIN chat.friend f ON f.uid=r.sender_uid AND f.friend_uid=r.receiver_uid
          WHERE r.status=1 AND r.handler_uid=r.receiver_uid AND r.handled_ts>0;'''), [['100000']])
        self.assertEqual(self.sql('SELECT COUNT(*) FROM message.message;'), [['0']])

    def test_seed_keeps_auto_increment_range(self):
        self.assertEqual(self.sql('SELECT MIN(uid),MAX(uid) FROM chat.user_account;'),
                         [['100000', '200000']])
        self.assertEqual(self.sql('SELECT MIN(conv_id),MAX(conv_id) FROM chat.conversation;'),
                         [['100000', '199999']])
        self.sql('INSERT INTO chat.user_account () VALUES ();')
        self.sql('INSERT INTO chat.conversation (creator_uid,conv_type) VALUES (200001,2);')
        self.assertEqual(self.sql('SELECT MAX(uid) FROM chat.user_account;'), [['200001']])
        self.assertEqual(self.sql('SELECT MAX(conv_id) FROM chat.conversation;'), [['200000']])
