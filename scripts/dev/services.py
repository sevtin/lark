#!/usr/bin/env python3
"""本地服务的构建、后台启动、状态检查与优雅停止。"""
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import time

ROOT = Path(__file__).resolve().parents[2]
RUN = ROOT / '.tmp/dev'
PID_FILE = RUN / 'pids.json'
SERVICES = ('user', 'friend', 'group', 'conversation', 'msg_store', 'msg',
            'history', 'oss', 'relay', 'gateway', 'wallet', 'red', 'scheduler', 'interfaces')


def load_pids():
    return json.loads(PID_FILE.read_text()) if PID_FILE.exists() else {}


def is_running(name, pid):
    if not pid:
        return False
    result = subprocess.run(['ps', '-p', str(pid), '-o', 'command='],
                            capture_output=True, text=True)
    return result.returncode == 0 and result.stdout.strip().startswith(
        str(RUN / 'bin' / name) + ' -cfg ')


def main():
    if len(sys.argv) != 2 or sys.argv[1] not in ('build', 'start', 'status', 'stop'):
        raise SystemExit('Usage: python3 scripts/dev/services.py build|start|status|stop')
    action = sys.argv[1]
    RUN.mkdir(parents=True, exist_ok=True)
    pids = load_pids()
    if action == 'build':
        env = os.environ.copy()
        env.pop('GOROOT', None)
        (RUN / 'bin').mkdir(exist_ok=True)
        for name in SERVICES:
            subprocess.run(['go', 'build', '-o', str(RUN / 'bin' / name),
                            f'./apps/{name}/cmd'], cwd=ROOT, env=env, check=True)
            print(f'{name}: built', flush=True)
        return
    if action == 'start':
        missing = [name for name in SERVICES if not (RUN / 'bin' / name).is_file()]
        if missing:
            raise SystemExit('Build first; missing binaries: ' + ', '.join(missing))
        (RUN / 'logs').mkdir(exist_ok=True)
        for name in SERVICES:
            if is_running(name, pids.get(name)):
                continue
            with (RUN / 'logs' / f'{name}.log').open('wb') as log:
                process = subprocess.Popen(
                    [str(RUN / 'bin' / name), '-cfg', f'configs/{name}.yaml'],
                    cwd=ROOT, stdout=log, stderr=subprocess.STDOUT,
                    start_new_session=True)
            pids[name] = process.pid
            PID_FILE.write_text(json.dumps(pids, indent=2))
        time.sleep(5)
    if action == 'stop':
        for name in reversed(SERVICES):
            pid = pids.get(name)
            if is_running(name, pid):
                os.kill(pid, signal.SIGTERM)
        deadline = time.monotonic() + 20
        while any(is_running(name, pids.get(name)) for name in SERVICES):
            if time.monotonic() >= deadline:
                raise SystemExit('Some services have not stopped; inspect .tmp/dev/logs/')
            time.sleep(0.2)
        PID_FILE.write_text('{}\n')
        print('All local services stopped; Docker dependencies retained.')
        return
    failed = []
    for name in SERVICES:
        pid = pids.get(name)
        running = is_running(name, pid)
        print(f'{name}: {"RUNNING" if running else "STOPPED"} (pid={pid})')
        if not running:
            failed.append(name)
    if failed:
        raise SystemExit('Inspect .tmp/dev/logs/: ' + ', '.join(failed))


if __name__ == '__main__':
    main()
