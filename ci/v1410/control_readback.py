#!/usr/bin/env python3
"""Stock CE native command receipt + independent synthetic state & tenant telemetry."""
from lab_api import *
from datetime import datetime
import re, subprocess, sys
assert os.environ.get('GITHUB_ACTIONS')=='true' and os.environ.get('RUNNER_OS')=='Linux'
project=os.environ['TP819_PROJECT']
assert re.fullmatch(r'tp819-ci-[0-9]+-[0-9]+',project)
assert ROOT==pathlib.Path(os.environ['RUNNER_TEMP'])/project/'stack'
admin,tenant=init()
state=read_private('p051-bound-ids.json')
ports={'mini':18081,'pro2':18082,'optout':18084}
channels={'mini':'1','pro2':'1','optout':'0'}
positive={'device_reported_success'}
negative={'device_reported_failure','expired','failed','fenced','publish_failed','device_failed'}

def snapshots():
    result={}
    for task,port in ports.items():
        raw=subprocess.check_output(['docker','exec',project+'-simulator','wget','-qO-',f'http://127.0.0.1:{port}/__lab/control-observation'],stderr=subprocess.DEVNULL,timeout=10)
        rows=json.loads(raw)
        assert set(rows)==({'1'} if task=='mini' else {'0','1'})
        for row in rows.values():
            assert set(row)=={'output','writes'} and type(row['output']) is bool and type(row['writes']) is int and row['writes']>=0
        result[task]=rows
    return result

def wait(label,fn,seconds=90):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        try:
            value=fn()
            if value is not None and value is not False:return value
        except (RuntimeError,TimeoutError,urllib.error.URLError):pass
        time.sleep(2)
    print('FAIL_GATE CONTROL '+label,flush=True)
    raise RuntimeError('timeout '+label)
def unchanged(before,seconds=3):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        assert snapshots()==before,'unauthorized/cross-binding mutation'
        time.sleep(.3)

def stamp(v):
    if isinstance(v,(float,int)) and not isinstance(v,bool):return v/1000 if v>1e12 else v
    if isinstance(v,str):return datetime.fromisoformat(v.replace('Z','+00:00')).timestamp()
    raise AssertionError('platform timestamp')
def current(task,want):
    dev=state[task]['device_id']
    rows=api('GET','/api/v1/telemetry/datas/current/'+dev,tenant)
    hits=[r for r in rows if r.get('device_id')==dev and r.get('key')=='output' and r.get('ts') is not None and type(r.get('value')) in (int,float) and r['value']==int(want)]
    return stamp(hits[0]['ts']) if len(hits)==1 else None
def newer(task,want,prev):
    ts=current(task,want);return ts if ts is not None and ts>prev else None
def history(task,want,prev):
    dev=state[task]['device_id'];now=int(time.time())
    rows=api('GET','/api/v1/telemetry/datas/history',tenant,query={'device_id':dev,'key':'output','start_time':now-600,'end_time':now+2})
    return any(r.get('device_id')==dev and r.get('key')=='output' and type(r.get('value')) in (float,int) and r['value']==int(want) and r.get('ts') is not None and stamp(r['ts'])>prev for r in rows)
def submit(task,want,token=tenant):
    assert type(want) is bool
    r=api('POST','/api/v1/command/datas/pub',token,{'device_id':state[task]['device_id'],'identify':'set_power','value':json.dumps({'value':want},separators=(',',':')),'ack_timeout_seconds':60})
    assert r.get('status')=='accepted' and re.fullmatch(r'[A-Za-z0-9_-]{16,128}',r.get('message_id',''))
    return r['message_id']
def terminal(task,mid,wanted):
    def check():
        r=api('GET','/api/v1/command/datas/status/'+mid,tenant)
        assert r.get('message_id')==mid and r.get('device_id')==state[task]['device_id'],'receipt identity mismatch'
        status=r.get('status')
        if status in positive|negative:
            assert status in wanted,'wrong terminal command status'
            return status
        return None
    return wait(task+' terminal command',check,90)

# Discover the exact stock-assigned device number + tenant; never use discovery ID
# as MQTT topic. Admin reconfigures official Agent only for this test container.
def install_assets(assets):
    install=read_private('p051-install-evidence.json')
    path='/api/v1/plugin/installs/'+install['id']
    old=api('GET',path,admin)
    config={'SONOFF_ALLOWED_CIDRS':'172.31.219.240/32','SONOFF_CONTROL_ASSETS':json.dumps(assets,separators=(',',':'))}
    row=api('PUT',path+'/config',admin,{'config':config})
    assert row['id']==install['id'] and row.get('generation') is not None
    def enabled():
        new=api('GET',path,admin)
        if new.get('state')=='failed':raise AssertionError('Agent config failed')
        return new.get('state')=='enabled' and new.get('health')=='ok' and new.get('generation',0)>old.get('generation',0) and all(new.get('config',{}).get(k)==v for k,v in config.items())
    wait('official config reactivation',enabled,180)
    expected=os.environ['TP819_CONTROL_IMAGE']
    assert re.fullmatch(r'sha256:[0-9a-f]{64}',expected)
    subprocess.run(['python3',str(pathlib.Path(__file__).resolve().parent/'verify_running_policy.py'),expected],check=True,timeout=45,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
    ledger=json.loads(subprocess.check_output(['docker','exec','tp-agent-'+project,'cat','/run/agent/state/state.json.activation'],stderr=subprocess.DEVNULL,timeout=30))
    cid=ledger['instances']['sonoff-local']['container_id']
    assert re.fullmatch(r'[0-9a-f]{64}',cid)
    actual=json.loads(subprocess.check_output(['docker','inspect','--format','{{json .Config.Env}}',cid],stderr=subprocess.DEVNULL,timeout=30))
    assert [v for v in actual if v.startswith('SONOFF_CONTROL_ASSETS=')]==['SONOFF_CONTROL_ASSETS='+config['SONOFF_CONTROL_ASSETS']]
    subprocess.run(['python3','tools/scope_sync.py','once','--stack-dir',str(ROOT)],cwd=ROOT,check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=60)
    print('PASS CONTROL official config reactivation and broker scope refresh',flush=True)

def probe(mode):
    info=state['mini'];detail=api('GET','/api/v1/device/detail/'+info['device_id'],tenant) if mode=='normal' else None
    if mode=='normal':
        v=detail.get('voucher');v=json.loads(v) if isinstance(v,str) else v;assert isinstance(v,dict) and v.get('username')
        fixture={'Username':v['username'],'Password':v.get('password') or '', 'Own':info['actual_device_number'],'Other':state['optout']['actual_device_number'],'Mode':'normal'}
        save_private('p051-acl.private.json',fixture)
    else:
        fixture=read_private('p051-acl.private.json');fixture['Mode']='revoked'
    subprocess.run([str(ROOT.parent/'private'/'p051-acl-probe')],input=json.dumps(fixture),text=True,check=True,timeout=35)

if sys.argv[1:] == ['--after-unbind']:
    subprocess.run(['python3','tools/scope_sync.py','once','--stack-dir',str(ROOT)],cwd=ROOT,check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=60)
    probe('revoked')
    before=snapshots()
    try:submit('mini',False)
    except RuntimeError:pass
    else:raise AssertionError('removed device command accepted')
    unchanged(before)
    print('PASS CONTROL deleted device command denied without any synthetic mutation',flush=True)
    raise SystemExit(0)
assert sys.argv[1:]==[]
baseline=snapshots()
assert baseline['mini']['1']=={'output':True,'writes':0}
assert baseline['pro2']=={'0':{'output':True,'writes':0},'1':{'output':False,'writes':0}}
assert baseline['optout']==baseline['pro2']
assert len(set(s['actual_device_number'] for s in state.values()))==len(state)
assert state['mini']['protocol']['control_enabled'] and state['pro2']['protocol']['control_enabled'] and not state['optout']['protocol']['control_enabled']
assets={state[t]['device_id']:{'tenant_id':state[t]['tenant_id'],'device_number':state[t]['actual_device_number'],'remote_id':state[t]['protocol']['remote_id'],'endpoint':state[t]['endpoint']} for t in ('mini','pro2')}
install_assets(assets)
# Only read-only subscriptions, no publisher injection. Verify broker returns QoS1
# own and 0x80 foreign/wildcard using an actual CE-issued device credential.
probe('normal');unchanged(baseline)
# A fresh poll after reactivation grants the scoped subscription; don't use a
# synthetic response or resend on timeout. Allow exactly one new command per state.
time.sleep(15)
for task in ('mini','pro2'):
    original=baseline[task][channels[task]]['output']
    prior=wait(task+' baseline current',lambda:current(task,original))
    for want in (not original,original):
        before=snapshots()
        mid=submit(task,want)
        terminal(task,mid,positive)
        expected=json.loads(json.dumps(before))
        expected[task][channels[task]]={'output':want,'writes':before[task][channels[task]]['writes']+1}
        assert snapshots()==expected,'independent fixture exact write/readback mismatch'
        prior_new=wait(task+' fresh current '+str(want),lambda:newer(task,want,prior))
        wait(task+' fresh history '+str(want),lambda:history(task,want,prior))
        prior=prior_new
        print('PASS CONTROL '+task+' '+('on' if want else 'off')+' native receipt independent fixture and fresh current/history',flush=True)
before=snapshots()
try:mid=submit('optout',False)
except RuntimeError:pass
else:terminal('optout',mid,negative)
unchanged(before)
print('PASS CONTROL opted-out binding denied without any synthetic mutation',flush=True)
# Foreign tenant does not know own tenant asset; attempt native API only against
# this run's disposable fixtures, never against any external production service.
other={'email':'tp819-lab-other@example.invalid','password':'Aa9!'+secrets.token_hex(9)}
api('POST','/api/v1/user',admin,{**other,'name':'TP819 Lab Other Tenant','phone_number':'2025550101','remark':'isolated test authorization'})
other_token=login(other)
try:api('GET','/api/v1/device/detail/'+state['mini']['device_id'],other_token)
except RuntimeError:pass
else:raise AssertionError('foreign tenant detail exposed')
try:submit('mini',False,other_token)
except RuntimeError:pass
else:raise AssertionError('foreign tenant command accepted')
unchanged(before)
print('PASS CONTROL cross-tenant device query and command denied without any synthetic mutation',flush=True)
# Per-device protocol opt-in revoked via tenant update, leaving independently
# approved operator map unchanged; immediately request command after readback.
revoked=state['mini'];cfg={**revoked['protocol'],'control_enabled':False}
api('PUT','/api/v1/device',tenant,{'id':revoked['device_id'],'protocol_config':json.dumps(cfg,separators=(',',':'))})
detail=api('GET','/api/v1/device/detail/'+revoked['device_id'],tenant)
assert json.loads(detail['protocol_config'])==cfg
try:mid=submit('mini',False)
except RuntimeError:pass
else:terminal('mini',mid,negative)
unchanged(before)
print('PASS CONTROL revoked binding denied without any synthetic mutation',flush=True)
print('PASS CONTROL all native command receipt and readback gates',flush=True)
