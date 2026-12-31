"""Isolated MySQL integration-test support (Python standard library only)."""
from pathlib import Path
import os
import queue
import re
import subprocess
import threading
import time
import unittest
import uuid

class MysqlTestCase(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.container = 'swallow-schema-test-' + uuid.uuid4().hex[:12]
        subprocess.run([
            'docker', 'run', '--detach', '--name', cls.container, '--network', 'none',
            '--env', 'MYSQL_ALLOW_EMPTY_PASSWORD=yes',
            os.environ.get('MYSQL_TEST_IMAGE', 'mysql:8.0.36'),
        ], check=True, capture_output=True, text=True, timeout=180)
        cls.addClassCleanup(subprocess.run, [
            'docker', 'rm', '--force', '--volumes', cls.container,
        ], check=True, capture_output=True, text=True, timeout=30)
        # The official image starts a temporary socket server during initialization.
        # TCP becomes available only after the final server starts.
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline:
            result = subprocess.run([
                'docker', 'exec', cls.container, 'mysqladmin', '-h127.0.0.1',
                '-uroot', 'ping', '--silent',
            ], capture_output=True, text=True, timeout=10)
            if result.returncode == 0:
                break
            time.sleep(0.5)
        else:
            logs = subprocess.run(['docker', 'logs', cls.container],
                                  capture_output=True, text=True, timeout=10)
            raise RuntimeError('MySQL did not start within 60 seconds: ' + logs.stdout + logs.stderr)
        cls.sql('CREATE DATABASE schema_check CHARACTER SET utf8mb4;', use_db=False)
        ver, mode = cls.sql('SELECT VERSION(),@@sql_mode;')[0]
        if not ver.startswith('8.0.') or 'STRICT_TRANS_TABLES' not in mode:
            raise RuntimeError(f'Tests require MySQL 8.0 with STRICT_TRANS_TABLES: {ver}, {mode}')

    @classmethod
    def sql(cls, statement, *, use_db=True, error=None):
        result = subprocess.run([
            'docker', 'exec', '-i', cls.container, 'mysql', '-uroot',
            '--default-character-set=utf8mb4', '--batch', '--skip-column-names',
            '--binary-as-hex',
        ], input=('USE schema_check;\n' if use_db else '') + statement,
            text=True, capture_output=True, timeout=30)
        if error is not None:
            if result.returncode == 0 or not re.search(rf'ERROR {error}\b', result.stderr):
                raise AssertionError(result.stdout + result.stderr)
        elif result.returncode:
            raise AssertionError(result.stderr)
        return [line.split('\t') for line in result.stdout.splitlines()]

    def session(self):
        session = MysqlSession(self.container)
        self.addCleanup(session.close)
        return session


class MysqlSession:
    """Persistent connection; explicit markers synchronize concurrent transactions."""

    def __init__(self, container):
        self.process = subprocess.Popen([
            'docker', 'exec', '-i', container, 'mysql', '-uroot',
            '--default-character-set=utf8mb4', '--batch', '--skip-column-names',
            '--binary-as-hex', '--unbuffered', 'schema_check',
        ], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
            text=True, bufsize=1)
        self.lines = queue.Queue()
        self.reader = threading.Thread(target=self._read, daemon=True)
        self.reader.start()

    def _read(self):
        for line in self.process.stdout:
            self.lines.put(line.rstrip('\n'))
        self.lines.put(None)

    def execute(self, statement):
        marker = 'done_' + uuid.uuid4().hex
        self.process.stdin.write(statement + f"\nSELECT '{marker}';\n")
        self.process.stdin.flush()
        rows = []
        while True:
            try:
                line = self.lines.get(timeout=15)
            except queue.Empty as exc:
                raise AssertionError(f'MySQL session timed out: {rows}') from exc
            if line == marker:
                return rows
            if line is None or line.startswith('ERROR '):
                raise AssertionError(f'MySQL session failed: {rows}, {line}')
            rows.append(line.split('\t'))

    def close(self):
        if self.process.poll() is None:
            try:
                self.process.stdin.write('ROLLBACK;\nquit\n')
                self.process.stdin.flush()
            except BrokenPipeError:
                pass
        try:
            self.process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            self.process.kill()
            self.process.wait(timeout=5)
        self.reader.join(timeout=5)
        self.process.stdin.close()
        self.process.stdout.close()
