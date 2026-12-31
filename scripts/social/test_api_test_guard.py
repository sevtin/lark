import unittest
import subprocess
from types import SimpleNamespace
from unittest.mock import patch
from scripts.social.api_test import require_test_database, wait_test_database, isolated_kafka

class DatabaseGuardTests(unittest.TestCase):
    def test_only_dedicated_tmpfs_container_is_allowed(self):
        require_test_database({'Config': {'Labels': {'com.docker.compose.project': 'swallow-social-test'}}, 'HostConfig': {'Tmpfs': {'/var/lib/mysql': ''}}})
        for inspected in ({},
            {'Config': {'Labels': {'com.docker.compose.project': 'production'}}, 'HostConfig': {'Tmpfs': {'/var/lib/mysql': ''}}},
            {'Config': {'Labels': {'com.docker.compose.project': 'swallow-social-test'}}, 'HostConfig': {'Tmpfs': None}}):
            with self.subTest(inspected=inspected), self.assertRaises(RuntimeError):
                require_test_database(inspected)

    def test_readiness_retries_a_stalled_probe(self):
        with patch('scripts.social.api_test.subprocess.run', side_effect=[subprocess.TimeoutExpired('mysql', 2), SimpleNamespace(returncode=0)]) as run, patch('scripts.social.api_test.time.sleep'):
            wait_test_database()
            self.assertEqual(run.call_count, 2)
            self.assertEqual(run.call_args.kwargs['timeout'], 2)

    def test_all_social_topics_use_a_dedicated_broker_and_cleanup_on_failure(self):
        with patch('scripts.social.api_test.free_port', return_value=29092), patch(
            'scripts.social.api_test.subprocess.run',
            return_value=SimpleNamespace(stdout=b'private-kafka-container\n'),
        ) as run:
            with self.assertRaisesRegex(RuntimeError, 'scenario failed'):
                with isolated_kafka('swallow-social-private') as (container, address):
                    self.assertEqual(container, 'private-kafka-container')
                    self.assertEqual(address, '127.0.0.1:29092')
                    raise RuntimeError('scenario failed')
            commands = [call.args[0] for call in run.call_args_list]
            self.assertTrue(all(command[:5] == ['docker', 'compose', '-p', 'swallow-social-private', '-f'] for command in commands))
            self.assertTrue(all('chatly02-kafka-1' not in command for command in commands))
            self.assertTrue(any('CHAT_MSG' in command for command in commands))
            self.assertTrue(any('CHAT_EVENT' in command for command in commands))
            self.assertEqual(commands[-1][-1], 'down')
            self.assertEqual(run.call_args.kwargs['env']['SOCIAL_TEST_KAFKA_PORT'], '29092')

if __name__ == '__main__':
    unittest.main()
