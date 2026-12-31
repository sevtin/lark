#!/usr/bin/env python3
"""在随机命名、临时数据卷的MySQL/Redis中运行真实资金事务测试。"""
from pathlib import Path
import os
import subprocess
import time
import uuid

ROOT = Path(__file__).resolve().parents[2]

def run(*args, **kwargs):
    return subprocess.run(args, check=True, text=True, **kwargs)

def main():
    prefix = 'swallow-funding-test-' + uuid.uuid4().hex[:10]
    mysql, redis = prefix + '-mysql', prefix + '-redis'
    created = []
    try:
        run('docker','run','-d','--name',mysql,'--tmpfs','/var/lib/mysql','-p','127.0.0.1::3306',
            '-e','MYSQL_ROOT_PASSWORD=funding-test-only','-e','MYSQL_ROOT_HOST=%','mysql:8.0.36', stdout=subprocess.DEVNULL)
        created.append(mysql)
        run('docker','run','-d','--name',redis,'-p','127.0.0.1::6379','redis:7.4-alpine',
            'redis-server','--notify-keyspace-events','Ex',stdout=subprocess.DEVNULL)
        created.append(redis)
        deadline = time.monotonic()+90
        while True:
            result = subprocess.run(['docker','exec',mysql,'mysqladmin','ping','-h127.0.0.1','-uroot','-pfunding-test-only'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
            if result.returncode == 0:
                break
            if time.monotonic()>deadline:
                raise RuntimeError('isolated MySQL did not start')
            time.sleep(.5)
        def address(name,port):
            return subprocess.check_output(['docker','port',name,str(port)],text=True).strip().splitlines()[0]
        env = os.environ.copy();env.pop('GOROOT',None)
        env['SWALLOW_FUNDING_TEST_MYSQL']='root:funding-test-only@tcp('+address(mysql,3306)+')/?parseTime=true'
        env['SWALLOW_FUNDING_TEST_REDIS']=address(redis,6379)
        run('go','test','-race','-count=1','-v','-run','Integration',
            './apps/wallet/internal/service','./apps/red/internal/service',
            './apps/msg_store/internal/service','./apps/user/internal/service','./apps/internal/funding',cwd=ROOT,env=env)
    finally:
        for name in reversed(created):
            subprocess.run(['docker','rm','-f',name],check=False,stdout=subprocess.DEVNULL)

if __name__=='__main__':
    main()
