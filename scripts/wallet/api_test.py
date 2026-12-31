#!/usr/bin/env python3
"""Isolated HTTP -> gRPC -> funds outbox -> Kafka -> message integration test.
Creates and destroys its own Docker Compose project; never targets an existing DB.
"""
import base64
import gzip
import concurrent.futures
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
import urllib.parse
import uuid

ROOT = Path(__file__).resolve().parents[2]
MSG_RESULT_PERMISSION_DENIED = 2703
CONVERSATION_RESTRICT_MEDIA = 1 << 1
LARGE_FORWARD_SOURCE_COUNT = 3
LARGE_FORWARD_SOURCE_TEXT_CHARS = 90000
LARGE_FORWARD_CARD_COUNT = 12

def port():
    with socket.socket() as s:
        s.bind(('127.0.0.1', 0))
        return s.getsockname()[1]

def run(*args, **kwargs):
    return subprocess.run(args, check=True, capture_output=True, text=True, **kwargs).stdout.strip()

def main():
    project = 'swallow-wallet-test-' + uuid.uuid4().hex[:8]
    env = dict(os.environ, MSG_TEST_KAFKA_PORT=str(port()))
    env.pop('GOROOT', None)
    compose = ['docker', 'compose', '-p', project, '-f', str(ROOT / 'scripts/msg/docker-compose.test.yaml')]
    processes = []
    logs = []
    def dc(*args, **kwargs):
        return run(*compose, *args, env=env, **kwargs)
    def sql(statement):
        return dc('exec', '-T', 'mysql', 'mysql', '-uroot', '-pmsg-test-only', '--batch', '--skip-column-names', input=statement)
    def wait_for(fn, timeout=60):
        end = time.monotonic() + timeout
        last = None
        while time.monotonic() < end:
            try:
                value = fn()
                if value:
                    return value
            except Exception as exc:
                last = exc
            for process, name in processes:
                if process.poll() is not None:
                    raise RuntimeError(name + ' exited')
            time.sleep(.2)
        raise TimeoutError(str(last))
    try:
        dc('up', '-d', '--wait', '--wait-timeout', '120')
        addr = lambda service, number: dc('port', service, str(number)).splitlines()[0]
        mysql, redis, etcd = addr('mysql',3306), addr('redis',6379), addr('etcd',2379)
        kafka = '127.0.0.1:' + env['MSG_TEST_KAFKA_PORT']
        wait_for(lambda: dc('exec','-T','kafka','/opt/kafka/bin/kafka-topics.sh','--bootstrap-server','kafka:9092','--list') is not None)
        for topic in ('CHAT_MSG','CHAT_MSG_STORE','CHAT_GROUP_MEMBER','CHAT_EVENT','CHAT_MSG_FORWARD_TASK','CHAT_MSG_BATCH_FORWARD','CHAT_MSG_FUNDING'):
            dc('exec','-T','kafka','/opt/kafka/bin/kafka-topics.sh','--bootstrap-server','kafka:9092','--create','--if-not-exists','--topic',topic,'--partitions','2','--replication-factor','1','--config','max.message.bytes=3145728')
        for name in ('schema_user.sql','schema_conversation.sql','schema_friend.sql','schema_group.sql','schema_user_list.sql','schema_message.sql','schema_message_relation.sql','schema_wallet.sql'):
            sql((ROOT / 'scripts/mysql' / name).read_text())
        dc('exec', '-T', 'redis', 'redis-cli', 'CONFIG', 'SET', 'notify-keyspace-events', 'Ex')
        sql("INSERT INTO message.service_state(id,epoch) VALUES(1,'msg-test');")
        assert sql("SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='message' AND TABLE_NAME='message_outbox' AND COLUMN_NAME='payload';")=='1'
        with tempfile.TemporaryDirectory(prefix='swallow-wallet-test-') as temporary:
            work = Path(temporary)
            names = ['user','friend','group','history','msg_store','msg','wallet','red','interfaces']
            ports = {name:port() for name in names}
            secret = 'isolated-message-service-secret-0123456789'
            token = {'secret':'isolated-access-token-secret-0123456789','issuer':'msg-test','access_ttl':'15m','refresh_ttl':'24h'}
            rediscfg = {'address':[redis],'single':True,'prefix':project+':','db':0}
            def build(name):
                run('go','build','-o',str(work/name),'./apps/'+name+'/cmd',cwd=ROOT,env=env)
            with concurrent.futures.ThreadPoolExecutor(max_workers=5) as pool:
                list(pool.map(build,names))
            for i,name in enumerate(names):
                cfg = {'name':name,'instance_id':name+'-test','node':i+20,'ip':'127.0.0.1','port':ports[name], 'namespace':'/'+project,
                       'service_secret':secret,'etcd':{'endpoints':[etcd]}, 'redis':rediscfg, 'token':token,
                       'mysql':{'address':mysql,'username':'root','password':'msg-test-only','db':{'user':'chat','conversation':'chat','friend':'chat','group':'chat','wallet':'chat','red':'chat'}.get(name,'message'),'charset':'utf8mb4','max_open_conns':30,'max_idle_conns':5,'log_level':1},
                       'code':{'mode':'development','development_code':'123456'},
                       'producer':{'max_message_bytes':3145728,'address':[kafka],'topic':'CHAT_MSG' if name=='msg' else 'CHAT_MSG_STORE','partitioner':0,'idempotent':True,'kafka_version':'2.8.0'},
                       'consumer':{'address':[kafka],'topic':['CHAT_MSG'],'group_id':'msg_store','kafka_version':'2.8.0','offsets_initial':-2,'return_errors':True}}
                dependencies = {
                    'interfaces': ('user', 'msg', 'history', 'friend', 'group', 'conversation', 'oss', 'wallet', 'red'),
                    'friend': ('user',), 'group': ('user', 'history'),
                    'history': ('user', 'friend', 'group'), 'msg': ('user', 'friend', 'group'),
                    'wallet': ('user', 'friend', 'history', 'group'), 'red': ('user', 'friend', 'history', 'group'),
                }.get(name, ())
                if dependencies:
                    cfg['grpc'] = {service: {'service_name': service, 'timeout': '5s'}
                                   for service in dependencies}
                if name in ('wallet', 'red'):
                    cfg['simulated'] = True
                    cfg['recharge'] = {'allow_without_pay_password': False}
                    cfg['producer']['topic'] = 'CHAT_MSG_FUNDING'
                if name == 'user':
                    cfg['ws_token'] = {'key': uuid.uuid4().hex[:16]}
                if name == 'group':
                    cfg['producer']['topic'] = 'CHAT_GROUP_MEMBER'
                    cfg['consumer'].update(topic=['CHAT_GROUP_MEMBER'], group_id='group_member')
                if name == 'msg':
                    cfg['consumer'].update(topic=['CHAT_MSG_FORWARD_TASK'], group_id='msg-batch-forward')
                if name == 'msg_store':
                    cfg['consumer']['topic']=['CHAT_MSG','CHAT_MSG_BATCH_FORWARD','CHAT_MSG_FUNDING']
                    for key in ('name','instance_id','namespace','service_secret','etcd'):
                        cfg.pop(key)
                path = work/(name+'.yaml');path.write_text(json.dumps(cfg))
                log = open(work/(name+'.log'),'w+');logs.append((name,log))
                process = subprocess.Popen([str(work/name),'-cfg',str(path)],cwd=ROOT,env=env,stdout=log,stderr=log)
                processes.append((process,name))
            base = 'http://127.0.0.1:'+str(ports['interfaces'])
            token_value = ''
            def api(path, data=None, method=None):
                if path.startswith('/api/msg/') and data is not None:
                    data = dict(data, expected_server_epoch='msg-test')
                headers = {'Content-Type':'application/json'}
                if token_value:headers['Authorization']='Bearer '+token_value
                request = urllib.request.Request(base+path, None if data is None else json.dumps(data).encode(), headers, method=method)
                with urllib.request.urlopen(request, timeout=10) as response:
                    return json.load(response)
            wait_for(lambda: urllib.request.urlopen(base+'/healthz',timeout=1).status==200)
            time.sleep(1)
            signup = {'country_code':'+81','phone':'7012345678','password':hashlib.md5(b'message-test-password').hexdigest(),'device_id':'message-test-device','platform':5,'code':'123456'}
            wait_for(lambda: api('/open/user/send_code',{'country_code':'+81','phone':'7012345678','purpose':'sign_up'}).get('code')==0)
            result = api('/open/user/sign_up',signup)
            assert result['code']==0,result
            token_value=result['data']['access_token'];uid=int(result['data']['uid'])
            sender_token=token_value
            other_signup=dict(signup,phone='7012345679',device_id='message-test-peer')
            assert api('/open/user/send_code',{'country_code':'+81','phone':other_signup['phone'],'purpose':'sign_up'})['code']==0
            registered_peer=api('/open/user/sign_up',other_signup)
            assert registered_peer['code']==0,registered_peer
            other=int(registered_peer['data']['uid'])
            peer_token=registered_peer['data']['access_token']
            sql(f"INSERT INTO chat.conversation(conv_id,creator_uid,conv_type,private_uid_low,private_uid_high,member_count,member_ver) VALUES(30,{uid},1,{uid},{other},2,1); INSERT INTO chat.conversation_member(conv_id,member_uid,member_ver) VALUES(30,{uid},1),(30,{other},1);")
            sql(f"INSERT INTO chat.friend(relation_id,uid,friend_uid,conv_id,ver) VALUES(1,{uid},{other},30,1),(2,{other},{uid},30,1);")
            def ok(path, data=None):
                result = api(path, data)
                assert result['code'] == 0, result
                return result.get('data')
            def get(path, **query):
                return ok(path+'?'+urllib.parse.urlencode(query))
            wallet = wait_for(lambda: api('/api/wallet/detail').get('data'))
            assert wallet['wallet']['balance'] == '0' and not wallet['has_pay_password'], wallet
            rejected = api('/api/wallet/recharge', {'request_id': str(uuid.uuid4()), 'amount': '10000'})
            assert rejected['code'] == 6003, rejected
            ok('/api/wallet/set_pay_password', {'pay_password': '123456'})
            key = str(uuid.uuid4())
            for _ in range(2): ok('/api/wallet/recharge', {'request_id': key, 'amount': '10000', 'uid': str(other)})
            assert get('/api/wallet/detail')['wallet']['balance'] == '10000'
            ok('/api/wallet/withdraw', {'request_id': str(uuid.uuid4()), 'amount': '1', 'pay_password': '123456'})
            def transfer(amount):
                request = {'request_id': str(uuid.uuid4()), 'conv_id': '30', 'conv_type': 1, 'amount': str(amount), 'pay_password': '123456', 'uid': str(other)}
                result = ok('/api/wallet/transfer', request)
                assert ok('/api/wallet/transfer', request)['biz_id'] == result['biz_id']
                assert get('/api/wallet/result', request_id=request['request_id'], operation=3)['request_state'] == 1
                return result['biz_id']
            first = transfer(700)
            token_value = peer_token
            for _ in range(2): ok('/api/wallet/receive_transfer', {'transfer_id': first})
            assert get('/api/wallet/detail')['wallet']['balance'] == '700'
            assert api('/api/wallet/return_transfer', {'transfer_id': first})['code'] == 6010
            token_value = sender_token
            second = transfer(500)
            token_value = peer_token
            for _ in range(2): ok('/api/wallet/return_transfer', {'transfer_id': second})
            token_value = sender_token
            def envelope(amount):
                request = {'request_id': str(uuid.uuid4()), 'conv_id': '30', 'conv_type': 1, 'amount': str(amount), 'pay_password': '123456', 'envelope_type': 1, 'receiver_type': 1, 'total_count': 1}
                result = ok('/api/red/send', request)
                assert ok('/api/red/send', request)['envelope_id'] == result['envelope_id']
                return result['envelope_id']
            first_red = envelope(500)
            token_value = peer_token
            for _ in range(2): ok('/api/red/claim', {'envelope_id': first_red})
            assert get('/api/red/detail', envelope_id=first_red)['my_claim']['amount'] == '500'
            token_value = sender_token
            expired = envelope(500)
            sql(f'UPDATE chat.red_envelope SET expires_ts=1 WHERE envelope_id={int(expired)};')
            # Advance only the isolated hint key; the business service checks DB time again.
            dc('exec','-T','redis','redis-cli','SET',project+':wallet:expire:envelope:'+expired,'1','PX','100')
            wait_for(lambda: sql(f'SELECT status FROM chat.red_envelope WHERE envelope_id={int(expired)};')=='4')
            assert get('/api/wallet/detail')['wallet']['balance'] == '8799'
            token_value = peer_token
            assert get('/api/wallet/detail')['wallet']['balance'] == '1200'
            token_value = sender_token
            wait_for(lambda: sql('SELECT COUNT(*) FROM message.message WHERE conv_id=30;') == '8')
            wait_for(lambda: sql('SELECT COUNT(*) FROM message.message_outbox WHERE delivery_status=0;') == '0')
            wait_for(lambda: sql('SELECT COUNT(*) FROM chat.wallet_outbox WHERE delivery_status<>1;') == '0')
            assert sql('SELECT COUNT(*) FROM chat.wallet_flow;') == '10'
            assert sql('SELECT COUNT(*) FROM message.message_request_receipt WHERE operation=\'fund_event\';') == '8'
            assert sql('SELECT COUNT(*) FROM message.message WHERE sender_uid=0 OR receiver_uid=0;') == '0'
            history = get('/api/history/list', conv_type=1, conv_id='30', limit=100)
            assert len(history['items']) == 8, history
            card = history['items'][0]
            denied = api('/api/msg/recall', {'conv_type':1,'conv_id':'30','msg_seq':card['msg_seq'],'request_uuid':str(uuid.uuid4())})
            assert denied['code'] != 0, denied
            forged = api('/api/msg/send', {'conv_type':1,'conv_id':'30','cli_msg_id':str(uuid.uuid4()),'msg_type':15,'body':'{}'})
            assert forged['code'] != 0, forged
            assert get('/api/wallet/result', request_id=str(uuid.uuid4()), operation=3)['request_state'] == 0
            token_value=sender_token
            group_id=ok('/api/group/create',{'conv_name':'Funding group','member_uids':[other]})['conversation']['conv_id']
            token_value=peer_token
            wait_for(lambda: get('/api/group/self_detail',conv_id=group_id))
            token_value=sender_token
            ok('/api/group/update_nickname',{'conv_id':group_id,'nickname':'资金群昵称'})
            group_transfer=ok('/api/wallet/transfer',{'request_id':str(uuid.uuid4()),'conv_id':group_id,'conv_type':2,'receiver_uid':str(other),'amount':'100','pay_password':'123456'})['biz_id']
            assert api('/api/wallet/receive_transfer',{'transfer_id':group_transfer})['code']==6007
            token_value=peer_token
            ok('/api/wallet/receive_transfer',{'transfer_id':group_transfer})
            token_value=sender_token
            group_red=ok('/api/red/send',{'request_id':str(uuid.uuid4()),'conv_id':group_id,'conv_type':2,'amount':'300','pay_password':'123456','envelope_type':2,'receiver_type':2,'total_count':2})['envelope_id']
            own_claim=ok('/api/red/claim',{'envelope_id':group_red})
            token_value=peer_token
            peer_claim=ok('/api/red/claim',{'envelope_id':group_red})
            assert int(own_claim['amount'])+int(peer_claim['amount'])==300
            assert ok('/api/red/claim',{'envelope_id':group_red})['claim_id']==peer_claim['claim_id']
            ok('/api/group/update_nickname',{'conv_id':group_id,'nickname':'红包领取群昵称'})
            group_detail=get('/api/red/detail',envelope_id=group_red)
            assert group_detail['envelope']['status']==2 and not group_detail['can_claim']
            participant=next(item for item in group_detail['claims'] if item['receiver_uid']==str(other))
            assert participant['receiver_name']=='红包领取群昵称' and int(participant['claimed_ts'])>0 and int(participant['amount'])>0
            assert group_detail['conv_type']==2 and group_detail['sender_name']
            wait_for(lambda: sql("SELECT COUNT(*) FROM message.message WHERE conv_id="+str(group_id)+" AND msg_type IN (12,13,15,16);")=='5')
            assert sql("SELECT COUNT(*) FROM chat.red_envelope_receiver WHERE envelope_id="+str(group_red)+";")=='0'
            assert sql("SELECT COUNT(*) FROM message.message_user_rule r JOIN message.message m ON m.conv_id=r.conv_id AND m.msg_seq=r.msg_seq WHERE m.conv_id="+str(group_id)+" AND m.msg_type=15;")=='2'
            history=get('/api/history/list',conv_type=2,conv_id=group_id,limit=100)
            assert any(item['msg_type']==12 for item in history['items'])
            assert all(item['sender_name']=='资金群昵称' for item in history['items'] if item['msg_type'] in (12,15))
            token_value=sender_token
            exclusive=ok('/api/red/send',{'request_id':str(uuid.uuid4()),'conv_id':group_id,'conv_type':2,'amount':'123','pay_password':'123456','envelope_type':1,'receiver_type':3,'receiver_uids':[int(other)],'total_count':1})['envelope_id']
            assert not get('/api/red/detail',envelope_id=exclusive)['can_claim']
            assert api('/api/red/claim',{'envelope_id':exclusive})['code']==6007
            token_value=peer_token
            assert get('/api/red/detail',envelope_id=exclusive)['can_claim']
            assert ok('/api/red/claim',{'envelope_id':exclusive})['amount']=='123'
            assert sql('SELECT COUNT(*) FROM chat.red_envelope_receiver WHERE envelope_id='+str(exclusive)+';')=='1'
            token_value=sender_token
            preview_group=ok('/api/group/create',{'conv_name':'Shared group card','member_uids':[]})['conversation']['conv_id']
            owner_card=get('/api/group/card',conv_id=preview_group)
            assert owner_card['is_member'] and owner_card['role']==2
            token_value=peer_token
            preview=get('/api/group/card',conv_id=preview_group)
            assert not preview['is_member'] and preview['can_join'] and preview['join_policy']==1
            assert 'permissions' not in preview['group'] and 'clear_seq' not in preview['group']
            assert api('/api/group/member_list?'+urllib.parse.urlencode({'conv_id':preview_group}))['code']==4403
            application=ok('/api/group/send_request',{'conv_id':preview_group,'request_msg':'来自群名片'})
            assert get('/api/group/card',conv_id=preview_group)['request_pending']
            token_value=sender_token
            ok('/api/group/accept_request',{'conv_id':preview_group,'request_id':application['request_id']})
            token_value=peer_token
            member_card=get('/api/group/card',conv_id=preview_group)
            assert member_card['is_member'] and member_card['role']==0
            token_value=sender_token
            ok('/api/group/add_admin',{'conv_id':preview_group,'target_uid':str(other),'admin_rights':8})
            token_value=peer_token
            admin_card=get('/api/group/card',conv_id=preview_group)
            assert admin_card['is_member'] and admin_card['role']==1 and int(admin_card['admin_rights'])==8
            token_value=sender_token
            ok('/api/group/update_config',{'conv_id':preview_group,'join_policy':2})
            token_value=peer_token
            ok('/api/group/leave',{'conv_id':preview_group})
            invite_card=get('/api/group/card',conv_id=preview_group)
            assert not invite_card['can_join'] and invite_card['join_policy']==2
            print('PASS: real HTTP/gRPC authorization, atomic wallets, password setup, recharge/withdraw, transfer receive/return, envelope claim/expiry, funding outbox -> shared Kafka consumer -> message outbox/history, original request dedup, no forged funding messages; group directed transfer and multi-share envelope')
    except Exception:
        try:
            print('Group tasks:', sql('SELECT batch_id,status,published_ts,member_uids FROM chat.group_member_batch;'))
            print('Group members:', sql('SELECT conv_id,member_uid,member_status FROM chat.conversation_member WHERE conv_type=2;'))
        except Exception as diagnostic_error:
            print('Diagnostic unavailable:', diagnostic_error)
        for name,log in logs:
            log.flush();log.seek(0);print('\n'+name+' log:\n'+log.read()[-10000:])
        raise
    finally:
        for process,_ in reversed(processes):process.terminate()
        for process,_ in reversed(processes):
            try:process.wait(timeout=10)
            except subprocess.TimeoutExpired:process.kill();process.wait()
        for _,log in logs:log.close()
        dc('down','--volumes','--remove-orphans')

if __name__=='__main__':main()
