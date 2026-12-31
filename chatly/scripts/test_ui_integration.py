"""Regression checks for QA config isolation and lock release; no services required."""
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import patch

MODULE = runpy.run_path(str(Path(__file__).with_name('ui-integration.py')))
CONFIG = 'name: user\ninstance_id: user-1\nnode: {node}\nport: 6800\ngrpc:\n  user:\n    port: 9999\n'


class UIIntegrationIsolationTest(unittest.TestCase):
    def test_node_rewrite_does_not_depend_on_development_node_or_spacing(self):
        for node in ('1', '17', '  32 # development node'):
            with self.subTest(node=node):
                result = MODULE['qa_user_config'](CONFIG.format(node=node), 'qa-user', 'qa-instance', 12345)
                self.assertIn('node: 1023\n', result)
                self.assertIn('name: qa-user\n', result)
                self.assertIn('instance_id: qa-instance\n', result)
                self.assertIn('port: 12345\n', result)
                self.assertIn('    port: 9999\n', result)

    def test_reserved_node_cannot_be_shared_with_development_user(self):
        with self.assertRaises(SystemExit):
            MODULE['qa_user_config'](CONFIG.format(node='1023'), 'qa-user', 'qa-instance', 12345)

    def test_missing_node_is_not_silently_left_at_default(self):
        with self.assertRaises(SystemExit):
            MODULE['qa_user_config'](CONFIG.format(node='1').replace('node: 1\n', ''), 'qa-user', 'qa-instance', 12345)

    def test_failure_releases_lock_even_while_traceback_is_retained(self):
        def fail():
            raise RuntimeError('fixture run failed')
        main = MODULE['main']
        with tempfile.TemporaryDirectory() as directory:
            with patch.dict(main.__globals__, ROOT=Path(directory), QA_LOCK_PATH=Path(directory) / 'qa.lock', run=fail):
                try:
                    main()
                except RuntimeError as error:
                    traceback = error.__traceback__
                else:
                    self.fail('expected injected run failure')
            self.assertIsNotNone(traceback)
            with patch.dict(main.__globals__, ROOT=Path(directory), QA_LOCK_PATH=Path(directory) / 'qa.lock', run=lambda: 7):
                self.assertEqual(main(), 7)


    def test_other_checkout_cannot_use_reserved_node_concurrently(self):
        main = MODULE['main']
        with tempfile.TemporaryDirectory() as directory:
            def nested_run():
                with patch.dict(main.__globals__, ROOT=Path(directory) / 'second-checkout', run=lambda: 0):
                    with self.assertRaises(SystemExit):
                        main()
                return 9
            with patch.dict(main.__globals__, ROOT=Path(directory) / 'first-checkout',
                            QA_LOCK_PATH=Path(directory) / 'shared-node.lock', run=nested_run):
                self.assertEqual(main(), 9)


if __name__ == '__main__':
    unittest.main()
