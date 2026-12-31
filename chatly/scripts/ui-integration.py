#!/usr/bin/env python3
"""Run real Chatly component scenarios with a private verification/session namespace.

Uses the existing local development DB and friend/group/message stack. Creates
only disposable users/groups; never resets databases or shared Redis limits.
"""
import fcntl
import os
from pathlib import Path
import re
import signal
import socket
import subprocess
import tempfile
import time
import urllib.request
import uuid

ROOT = Path(__file__).resolve().parents[2]
QA_USER_NODE = 1023
QA_LOCK_PATH = Path(tempfile.gettempdir()) / f'swallow-qa-ui-node-{QA_USER_NODE}.lock'


def port():
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        return sock.getsockname()[1]


def qa_user_config(source, service_name, instance_id, user_port):
    node = re.search(r'(?m)^node:[ \t]*(\d+)[ \t]*(?:#[^\n]*)?$', source)
    if node is None:
        raise SystemExit('Expected a top-level numeric Snowflake node in user config')
    if int(node[1]) == QA_USER_NODE:
        raise SystemExit(f'Development user already occupies QA Snowflake node {QA_USER_NODE}')
    changes = {'name': service_name, 'instance_id': instance_id,
               'node': QA_USER_NODE, 'port': user_port}
    for key, value in changes.items():
        source, count = re.subn(rf'(?m)^{key}:[^\n]*$', f'{key}: {value}', source)
        if count != 1:
            raise SystemExit(f'Expected one top-level {key} in user config')
    return source


def main():
    # Hold the reserved node until the run and all cleanup finish, including errors.
    lock_path = QA_LOCK_PATH
    lock_path.parent.mkdir(parents=True, exist_ok=True)
    with lock_path.open('a') as node_lock:
        try:
            fcntl.flock(node_lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise SystemExit(f'Another UI integration run holds QA Snowflake node {QA_USER_NODE}')
        return run()


def run():
    user_source = (ROOT / 'configs/user.yaml').read_text()
    http_source = (ROOT / 'configs/interfaces.yaml').read_text()
    if 'address: 127.0.0.1:3306' not in user_source or 'endpoints: [127.0.0.1:2379]' not in user_source:
        raise SystemExit('Only the documented local development environment is supported')
    for source in (user_source, http_source):
        if source.count('prefix: "sw:"') != 1 or 'address: [127.0.0.1:6379]' not in source:
            raise SystemExit('Expected local Redis settings; refusing to reuse a shared auth namespace')
    code = re.search(r"development_code: ['\"]?([0-9]{6})", user_source)
    if not code:
        raise SystemExit('A local development verification code is required')
    namespace = 'qa-ui-' + uuid.uuid4().hex
    service_name = namespace + '-user'
    user_port, http_port = port(), port()
    env = os.environ.copy()
    env.pop('GOROOT', None)
    env.update(CHATLY_UI_INTEGRATION='1', CHATLY_TEST_CODE=code[1],
               CHATLY_TEST_BASE=f'http://127.0.0.1:{http_port}')
    processes = []
    with tempfile.TemporaryDirectory(prefix='chatly-ui-') as directory:
        work = Path(directory)
        user_cfg = qa_user_config(user_source, service_name, namespace, user_port)
        http_cfg = http_source.replace('service_name: user', f'service_name: {service_name}').replace(
            'port: 8080', f'port: {http_port}')
        try:
            for name, config in [('user', user_cfg), ('interfaces', http_cfg)]:
                subprocess.run(['go', 'build', '-o', str(work / name), f'./apps/{name}/cmd'],
                               cwd=ROOT, env=env, check=True)
                path = work / (name + '.yaml')
                path.write_text(config.replace('prefix: "sw:"', f"prefix: '{namespace}:'"))
                with (work / (name + '.log')).open('w') as log:
                    processes.append(subprocess.Popen([str(work / name), '-cfg', str(path)],
                                     cwd=ROOT, env=env, stdout=log, stderr=log))
            print('Temporary QA HTTP:', env['CHATLY_TEST_BASE'], flush=True)
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
            deadline = time.monotonic() + 30
            last_error = None
            while True:
                try:
                    with opener.open(env['CHATLY_TEST_BASE'] + '/healthz', timeout=1) as response:
                        if 200 <= response.status < 300:
                            break
                except OSError as exc:
                    last_error = exc
                if any(process.poll() is not None for process in processes) or time.monotonic() > deadline:
                    raise RuntimeError('Temporary QA services did not become ready: ' + str(last_error))
                time.sleep(0.2)
            result = subprocess.run(['npm', 'test', '--', 'tests/api-scenarios.integration.test.ts'],
                                    cwd=ROOT / 'chatly', env=env)
            if result.returncode:
                for name in ('user', 'interfaces'):
                    print((work / (name + '.log')).read_text()[-2500:])
            return result.returncode
        finally:
            for process in reversed(processes):
                if process.poll() is None:
                    process.send_signal(signal.SIGTERM)
            for process in processes:
                try:
                    process.wait(timeout=15)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()
            keys = subprocess.check_output(['redis-cli', '--scan', '--pattern', namespace + ':*'], text=True).splitlines()
            for start in range(0, len(keys), 100):
                subprocess.run(['redis-cli', 'UNLINK', *keys[start:start + 100]],
                               check=True, stdout=subprocess.DEVNULL)


if __name__ == '__main__':
    raise SystemExit(main())
