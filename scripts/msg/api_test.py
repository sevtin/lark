#!/usr/bin/env python3
"""Isolated seven-process HTTP -> gRPC -> Kafka -> MySQL message integration test.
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
    project = 'swallow-msg-test-' + uuid.uuid4().hex[:8]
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
        for name in ('schema_user.sql','schema_conversation.sql','schema_friend.sql','schema_group.sql','schema_message.sql','schema_message_relation.sql','schema_wallet.sql'):
            sql((ROOT / 'scripts/mysql' / name).read_text())
        sql("INSERT INTO message.service_state(id,epoch) VALUES(1,'msg-test');")
        assert sql("SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA='message' AND TABLE_NAME='message_outbox' AND COLUMN_NAME='payload';")=='1'
        with tempfile.TemporaryDirectory(prefix='swallow-msg-test-') as temporary:
            work = Path(temporary)
            names = ['user','friend','group','history','msg_store','msg','interfaces']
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
                       'mysql':{'address':mysql,'username':'root','password':'msg-test-only','db':{'user':'chat','conversation':'chat','friend':'chat','group':'chat'}.get(name,'message'),'charset':'utf8mb4','max_open_conns':30,'max_idle_conns':5,'log_level':1},
                       'code':{'mode':'development','development_code':'123456'},
                       'producer':{'max_message_bytes':3145728,'address':[kafka],'topic':'CHAT_MSG' if name=='msg' else 'CHAT_MSG_STORE','partitioner':0,'idempotent':True,'kafka_version':'2.8.0'},
                       'consumer':{'address':[kafka],'topic':['CHAT_MSG'],'group_id':'msg_store','kafka_version':'2.8.0','offsets_initial':-2,'return_errors':True}}
                dependencies = {
                    'interfaces': ('user', 'msg', 'history', 'friend', 'group', 'conversation', 'oss', 'wallet', 'red'),
                    'friend': ('user',), 'group': ('user', 'history'),
                    'history': ('user', 'friend', 'group'), 'msg': ('user', 'friend', 'group'),
                }.get(name, ())
                if dependencies:
                    cfg['grpc'] = {service: {'service_name': service, 'timeout': '5s'}
                                   for service in dependencies}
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
            sql(f"INSERT INTO chat.conversation(conv_id,creator_uid,conv_type,member_count,member_ver) VALUES(10,{uid},2,2,1),(20,{uid},2,1,1); INSERT INTO chat.conversation_member(conv_id,member_uid,role,member_ver) VALUES(10,{uid},2,1),(10,{other},0,1),(20,{uid},2,1);")
            assert api('/api/user/update', {'nickname':'profile-name','avatar_small':'avatar.png'})['code']==0
            sql(f"UPDATE chat.conversation_member SET alias='group-name' WHERE conv_id=10 AND member_uid={uid};")
            request_id=str(uuid.uuid4())
            payload={'conv_type':2,'conv_id':'10','cli_msg_id':request_id,'msg_type':1,'body':json.dumps({'content':'hello'}),'uid':str(other)}
            accepted=api('/api/msg/send',payload);assert accepted['code']==0,accepted
            assert accepted['data']['accepted'] is True
            row=wait_for(lambda: sql('SELECT msg_seq,srv_msg_id,sender_uid,change_seq FROM message.message WHERE conv_id=10 AND sender_uid<>0;'))
            seq,server_id,sender,version=map(int,row.split('\t'));assert sender==uid
            assert sql(f'SELECT conv_type FROM message.message WHERE conv_id=10 AND msg_seq={seq};')=='2'
            assert sql(f'SELECT sender_name,sender_avatar FROM message.message WHERE conv_id=10 AND msg_seq={seq};')=='group-name\tavatar.png'
            def history_get(endpoint, **fields):
                return api('/api/history/'+endpoint+'?'+urllib.parse.urlencode(fields),method='GET')
            snapshot=history_get('list',conv_type=2,conv_id='10',limit=1)
            assert snapshot['code']==0,snapshot
            baseline=snapshot['data']['sync_token']
            fingerprint=snapshot['data']['position']['access_fingerprint']
            covered=snapshot['data']['covered_range']
            assert int(covered['lower_seq'])<=seq<=int(covered['upper_seq'])
            calibrated=api('/api/history/batch_get',{'conv_type':2,'conv_id':'10','seqs':[seq,seq+1000000],'access_fingerprint':fingerprint})
            assert calibrated['code']==0,calibrated
            assert [item['availability'] for item in calibrated['data']['items']]==[1,3],calibrated
            outcome=history_get('result',conv_id='10',operation='send',request_uuid=request_id,expected_server_epoch='msg-test')
            assert outcome['code']==0 and outcome['data']['state']==1,outcome
            mismatch=history_get('result',conv_id='10',operation='send',request_uuid=request_id,expected_server_epoch='other-data')
            assert mismatch['code']==2412,mismatch

            invalid_read=str(uuid.uuid4())
            assert api('/api/msg/mark_read',{'conv_type':2,'conv_id':'10','read_seq':str(seq+1000),'request_uuid':invalid_read})['code']!=0
            assert sql(f"SELECT COUNT(*) FROM message.message_request_receipt WHERE request_uuid='{invalid_read}';")=='0'
            assert api('/api/msg/send',payload)['code']==0
            time.sleep(.5)
            assert sql('SELECT COUNT(*) FROM message.message WHERE conv_id=10;')=='1'
            malformed=api('/api/msg/send',{'conv_type':2,'conv_id':'10','cli_msg_id':str(uuid.uuid4()),'msg_type':1,'body':'invalid'})
            assert malformed['code']!=0
            def mutate(operation, **fields):
                request=dict(conv_type=2,conv_id='10',msg_seq=str(seq),request_uuid=str(uuid.uuid4()),**fields)
                response=api('/api/msg/'+operation,request)
                assert response['code']==0,response
                return request
            mutate('update',body=json.dumps({'content':'edited'}),expected_change_seq=str(version))
            wait_for(lambda: 'edited' in sql(f'SELECT body FROM message.message WHERE conv_id=10 AND msg_seq={seq};'))
            delta=history_get('sync',conv_type=2,conv_id='10',sync_token=baseline,limit=1)
            assert delta['code']==0,delta
            assert len(delta['data']['items'])==1 and int(delta['data']['items'][0]['msg_seq'])==seq,delta
            print('PASS: history snapshot coverage, exact-position calibration, incremental edit and durable command result')

            stale_version=str(uuid.uuid4())
            assert api('/api/msg/update',{'conv_type':2,'conv_id':'10','msg_seq':str(seq),'request_uuid':stale_version,'body':json.dumps({'content':'stale'}),'expected_change_seq':str(version)})['code']!=0
            assert sql(f"SELECT COUNT(*) FROM message.message_request_receipt WHERE request_uuid='{stale_version}';")=='0'
            mutate('mark_read',read_seq=str(seq))
            wait_for(lambda: sql(f'SELECT read_seq FROM message.message_read_state WHERE conv_id=10 AND uid={uid};')==str(seq))
            mutate('pin')
            wait_for(lambda: sql('SELECT COUNT(*) FROM message.message_pin WHERE deleted_ts=0;')=='1')
            mutate('unpin')
            wait_for(lambda: sql('SELECT COUNT(*) FROM message.message_pin WHERE deleted_ts=0;')=='0')
            assert api('/api/user/update', {'nickname':'new-name','avatar_small':'new.png'})['code']==0
            forwarded=api('/api/msg/forward',{'conv_type':2,'conv_id':'20','cli_msg_id':str(uuid.uuid4()),'items':[{'conv_id':'10','srv_msg_id':str(server_id)}],'title':'forward'})
            assert forwarded['code']==0,forwarded
            wait_for(lambda: sql('SELECT COUNT(*) FROM message.message WHERE conv_id=20;')=='1')
            assert sql('SELECT sender_name,sender_avatar FROM message.message WHERE conv_id=20;')=='new-name\tnew.png'
            recall_request=mutate('recall')
            wait_for(lambda: sql(f'SELECT status FROM message.message WHERE conv_id=10 AND msg_seq={seq};')=='1')
            assert sql(f'SELECT LENGTH(body) FROM message.message WHERE conv_id=10 AND msg_seq={seq};')=='0'
            assert api('/api/msg/recall',recall_request)['code']==0
            assert sql('SELECT COUNT(*) FROM message.message WHERE conv_id=10 AND msg_type=11 AND unread_mode=0;')=='1'
            second=str(uuid.uuid4());payload.update(cli_msg_id=second,body=json.dumps({'content':'delete me'}))
            assert api('/api/msg/send',payload)['code']==0
            seq=int(wait_for(lambda: sql(f"SELECT msg_seq FROM message.message WHERE cli_msg_id='{second}';")))
            delete_request=mutate('delete')
            wait_for(lambda: sql(f'SELECT COUNT(*) FROM message.message_user_delete WHERE msg_seq={seq};')=='1')
            assert sql(f'SELECT body FROM message.message WHERE msg_seq={seq};')
            assert api('/api/msg/delete',delete_request)['code']==0
            assert api('/api/msg/pin',{'conv_type':2,'conv_id':'10','msg_seq':str(seq),'request_uuid':str(uuid.uuid4())})['code']!=0
            wait_for(lambda: sql('SELECT COUNT(*) FROM message.message_outbox WHERE delivery_status=0;')=='0')
            # The message path must work without any conversation service process.
            sql(f"INSERT INTO chat.conversation(conv_id,creator_uid,conv_type,private_uid_low,private_uid_high,member_count) VALUES(30,{uid},1,{uid},{other},2); INSERT INTO chat.conversation_member(conv_id,member_uid) VALUES(30,{uid}),(30,{other});")
            sql(f"INSERT INTO chat.friend(relation_id,uid,friend_uid,conv_id,ver) VALUES(1,{uid},{other},30,1),(2,{other},{uid},30,1);")
            sql(f"UPDATE chat.friend SET remark=IF(uid={other},'peer-remark','wrong-direction') WHERE conv_id=30;")
            private_id=str(uuid.uuid4())
            private={'conv_type':1,'conv_id':'30','cli_msg_id':private_id,'msg_type':1,'body':json.dumps({'content':'private'})}
            assert api('/api/msg/send',dict(private,conv_type=2))['code']!=0
            assert sql(f"SELECT COUNT(*) FROM message.message_request_receipt WHERE request_uuid='{private_id}';")=='0'
            assert api('/api/msg/send',private)['code']==0
            wait_for(lambda: sql(f"SELECT receiver_uid FROM message.message WHERE cli_msg_id='{private_id}';")==str(other))
            assert sql(f"SELECT sender_name,sender_avatar FROM message.message WHERE cli_msg_id='{private_id}';")=='peer-remark\tnew.png'
            assert history_get('list',conv_type=1,conv_id='30',limit=1)['data']['items'][0]['sender_name']==''
            token_value=peer_token
            assert history_get('list',conv_type=1,conv_id='30',limit=1)['data']['items'][0]['sender_name']=='peer-remark'
            token_value=sender_token
            print('PASS: sender gRPC, profile invalidation, group alias, forward snapshot, private remark isolation')
            assert sql(f"SELECT conv_type FROM message.message WHERE cli_msg_id='{private_id}';")=='1'
            assert api('/api/msg/send',dict(private,conv_type=2))['code']!=0
            assert api('/api/msg/send',dict(private,cli_msg_id=str(uuid.uuid4()),conv_type=0))['code']!=0
            # Either missing direction blocks new sends, while the other relation and history remain.
            for owner, friend in ((uid, other), (other, uid)):
                sql(f"UPDATE chat.friend SET deleted_ts=1 WHERE uid={owner} AND friend_uid={friend};")
                blocked_id=str(uuid.uuid4())
                rejected=api('/api/msg/send',dict(private,cli_msg_id=blocked_id))
                assert rejected['code']==MSG_RESULT_PERMISSION_DENIED,rejected
                assert sql(f"SELECT COUNT(*) FROM message.message_request_receipt WHERE request_uuid='{blocked_id}';")=='0'
                assert sql(f"SELECT COUNT(*) FROM message.message WHERE cli_msg_id='{blocked_id}';")=='0'
                assert sql(f"SELECT COUNT(*) FROM chat.friend WHERE uid={friend} AND friend_uid={owner} AND deleted_ts=0;")=='1'
                history=api('/api/history/list?conv_id=30&conv_type=1')
                assert history['code']==0 and any(item.get('cli_msg_id')==private_id for item in history['data']['items']),history
                sql(f"UPDATE chat.friend SET deleted_ts=0 WHERE uid={owner} AND friend_uid={friend};")
            private_seq=int(sql(f"SELECT msg_seq FROM message.message WHERE cli_msg_id='{private_id}';"))
            token_value=peer_token
            read_request={'conv_type':1,'conv_id':'30','read_seq':str(private_seq),'request_uuid':str(uuid.uuid4())}
            assert api('/api/msg/mark_read',read_request)['code']==0
            wait_for(lambda: sql(f"SELECT read_seq FROM message.message_read_state WHERE conv_id=30 AND uid={other};")==str(private_seq))
            token_value=sender_token
            history=api('/api/history/list?conv_id=30&conv_type=1')
            assert history['code']==0 and history['data'].get('peer_read_seq') is None,history
            snapshot=api('/api/history/list?conv_id=30&conv_type=1&include_peer_read=true')
            assert snapshot['code']==0 and snapshot['data']['peer_read_seq']==str(private_seq),snapshot
            for field in ('items','next_seq','has_more'):
                assert snapshot['data'][field]==history['data'][field],(field,history,snapshot)
            print(run('go','run','./scripts/msg','-broker',kafka,'-topic','CHAT_EVENT','-direct-read',cwd=ROOT,env=env))
            def receipt_events():
                offsets=dc('exec','-T','kafka','/opt/kafka/bin/kafka-get-offsets.sh','--bootstrap-server','kafka:9092','--topic','CHAT_EVENT','--time','latest')
                return sum(int(line.rsplit(':',1)[1]) for line in offsets.splitlines() if line.startswith('CHAT_EVENT:'))
            receipts_before=receipt_events()
            token_value=peer_token
            read_request['request_uuid']=str(uuid.uuid4())
            assert api('/api/msg/mark_read',read_request)['code']==0
            wait_for(lambda: sql(f"SELECT COUNT(*) FROM message.message_request_receipt WHERE request_uuid='{read_request['request_uuid']}';")=='1')
            token_value=sender_token
            wait_for(lambda: sql('SELECT COUNT(*) FROM message.message_outbox WHERE delivery_status=0;')=='0')
            assert receipt_events()==receipts_before
            print('PASS: private peer read snapshot, best-effort event and unchanged-watermark suppression')
            restricted=str(uuid.uuid4())
            send=dict(payload,cli_msg_id=restricted,visible_uids=[other])
            assert api('/api/msg/send',send)['code']==0
            pos=wait_for(lambda:sql(f"SELECT msg_seq FROM message.message WHERE cli_msg_id='{restricted}';"))
            assert sql(f"SELECT COUNT(*) FROM message.message_user_rule WHERE conv_id=10 AND msg_seq={pos} AND uid IN ({uid},{other});")=='2'
            assert sql(f"SELECT msg_count FROM message.message_read_state WHERE conv_id=10 AND uid={other};")=='-1'
            page=api('/api/history/list?conv_id=10&conv_type=2')
            assert page['code']==0 and int(page['data']['items'][0]['msg_seq'])==int(pos),page
            wait_for(lambda: sql('SELECT COUNT(*) FROM message.message_outbox WHERE delivery_status=0;')=='0')
            print("PASS: directed send, rules, target count and sender history")
            # Real bulk SEQ allocation/write and sender suppression; 501 valid targets span two batches.
            def target_gzip(groups):
                return base64.b64encode(gzip.compress(json.dumps(groups).encode())).decode()
            conv_ids=list(range(1000,1501))
            sql('INSERT INTO chat.conversation(conv_id,creator_uid,conv_type,member_count,member_ver) VALUES '+','.join(f'({cid},{uid},2,1,1)' for cid in conv_ids)+';')
            sql('INSERT INTO chat.conversation_member(conv_id,member_uid,role,member_ver) VALUES '+','.join(f'({cid},{uid},2,1)' for cid in conv_ids)+';')
            # The server must reject active member restrictions and real non-member targets,
            # even when the client deliberately includes them in its gzip target list.
            sql(f"UPDATE chat.conversation_member SET banned_rights={CONVERSATION_RESTRICT_MEDIA},banned_until_ts=0 WHERE conv_id=30 AND member_uid={uid};")
            sql(f"INSERT INTO chat.conversation(conv_id,creator_uid,conv_type,member_count,member_ver) VALUES(999999,{other},2,1,1); INSERT INTO chat.conversation_member(conv_id,member_uid,member_ver) VALUES(999999,{other},1);")
            private_count=sql('SELECT COUNT(*) FROM message.message WHERE conv_id=30;')
            task_id=str(uuid.uuid4())
            bulk={'request_uuid':task_id,'uid':str(other),'targets_gzip':target_gzip([{'conv_type':1,'conv_ids':['30']},{'conv_type':2,'conv_ids':[str(cid) for cid in conv_ids]+['999998','999999']}]),'items':[{'conv_id':'30','srv_msg_id':sql(f"SELECT srv_msg_id FROM message.message WHERE cli_msg_id='{private_id}';")}],'title':'bulk-forward'}
            bulk['mode']=2
            accepted=api('/api/msg/batch_forward',bulk)
            assert accepted['code']==0 and accepted['data']['target_count']==len(conv_ids)+3,accepted
            wait_for(lambda: sql('SELECT COUNT(*) FROM message.message WHERE conv_id BETWEEN 1000 AND 1500;')=='501')
            assert sql('SELECT COUNT(*) FROM message.message_commit_head WHERE conv_id BETWEEN 1000 AND 1500 AND msg_seq=1 AND event_seq=1 AND total_msg_count=1;')=='501'
            assert sql(f'SELECT COUNT(*) FROM message.message_read_state WHERE conv_id BETWEEN 1000 AND 1500 AND uid={uid} AND msg_count=1;')=='501'
            assert sql(f"SELECT COUNT(*) FROM message.message_outbox WHERE stream_id BETWEEN 1000 AND 1500 AND JSON_EXTRACT(payload,'$.excluded_uids[0]')={uid};")=='501'
            assert api('/api/msg/batch_forward',bulk)['code']==0
            time.sleep(1)
            assert sql('SELECT COUNT(*) FROM message.message WHERE conv_id BETWEEN 1000 AND 1500;')=='501'
            print(run('go','run','./scripts/msg','-broker',kafka,'-topic','CHAT_EVENT','-batch-forward',task_id,cwd=ROOT,env=env))
            assert sql('SELECT COUNT(*) FROM message.message WHERE conv_id=30;')==private_count
            assert sql('SELECT COUNT(*) FROM message.message WHERE conv_id IN (999998,999999);')=='0'
            # An exhausted counter filters only its conversation; other targets and the next batch commit.
            failure_ids=list(range(4000,4501))
            sql('INSERT INTO chat.conversation(conv_id,creator_uid,conv_type,member_count,member_ver) VALUES '+','.join(f'({cid},{uid},2,1,1)' for cid in failure_ids)+';')
            sql('INSERT INTO chat.conversation_member(conv_id,member_uid,role,member_ver) VALUES '+','.join(f'({cid},{uid},2,1)' for cid in failure_ids)+';')
            sql("INSERT INTO message.seq_counters(namespace,conv_id,high_watermark) VALUES('msg-store-message',4000,9007199254740991);")
            failed_task=str(uuid.uuid4())
            bulk.update(request_uuid=failed_task,targets_gzip=target_gzip([{'conv_type':2,'conv_ids':[str(cid) for cid in failure_ids]}]))
            assert api('/api/msg/batch_forward',bulk)['code']==0
            wait_for(lambda: sql('SELECT COUNT(*) FROM message.message WHERE conv_id=4500;')=='1')
            assert sql('SELECT COUNT(*) FROM message.message WHERE conv_id=4000;')=='0'
            assert sql('SELECT COUNT(*) FROM message.message WHERE conv_id BETWEEN 4001 AND 4499;')=='499'
            print(run('go','run','./scripts/msg','-broker',kafka,'-topic','CHAT_EVENT','-batch-forward',failed_task,cwd=ROOT,env=env))
            print('PASS: bulk SEQ/write, permission filtering, replay, individual SEQ failure filtering and last-batch completion')
            # Merged snapshots can exceed the default 4MiB gRPC receive limit as a page.
            large_sources=[]
            for index in range(LARGE_FORWARD_SOURCE_COUNT):
                source_id=str(uuid.uuid4())
                sent=api('/api/msg/send',{'conv_type':2,'conv_id':'10','cli_msg_id':source_id,'msg_type':1,'body':json.dumps({'content':'x'*LARGE_FORWARD_SOURCE_TEXT_CHARS})})
                assert sent['code']==0,sent
                source_srv_id=wait_for(lambda: sql(f"SELECT srv_msg_id FROM message.message WHERE conv_id=10 AND cli_msg_id='{source_id}';"))
                large_sources.append({'conv_id':'10','srv_msg_id':source_srv_id})
            large_forward_ids=[]
            for index in range(LARGE_FORWARD_CARD_COUNT):
                forward_id=str(uuid.uuid4())
                large_forward_ids.append(forward_id)
                result=api('/api/msg/forward',{'conv_type':2,'conv_id':'20','cli_msg_id':forward_id,'items':large_sources,'title':'Large merged regression'})
                assert result['code']==0,result
            wait_for(lambda: sql("SELECT COUNT(*) FROM message.message WHERE conv_id=20 AND cli_msg_id IN ("+','.join("'"+item+"'" for item in large_forward_ids)+");")==str(LARGE_FORWARD_CARD_COUNT))
            large_page=history_get('list',conv_type=2,conv_id='20',limit=100)
            assert large_page['code']==0,large_page
            assert set(large_forward_ids).issubset({item.get('cli_msg_id') for item in large_page['data']['items']})
            print('PASS: history page reads 12 merged snapshots exceeding 4MiB')
            event_count=int(sql('SELECT COUNT(*) FROM message.message_outbox;'))
            print(run('go','run','./scripts/msg','-broker',kafka,'-minimum',str(event_count),cwd=ROOT,env=env))
            print('PASS: 8 APIs; HTTP identity protection; Kafka acceptance/consumer; retry dedup; update; read; pins; forward; recall; personal delete; outbox delivery')
    except Exception:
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
