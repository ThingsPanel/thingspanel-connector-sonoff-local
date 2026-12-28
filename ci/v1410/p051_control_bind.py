#!/usr/bin/env python3
from lab_api import *
import pathlib
admin,tenant=init()
catalog=api('GET','/api/v1/plugin/catalog',admin)
installation=next(e['installation'] for e in catalog if e['id']=='sonoff-local')
if installation['state']!='enabled':raise RuntimeError('Plugin is not enabled; do not create bindings')
plugin=api('GET','/api/v1/service/plugin/info',tenant,query={'service_identifier':'sonoff-local'})
print('Service plugin info keys',list(plugin) if isinstance(plugin,dict) else type(plugin).__name__)
plugin_id=plugin.get('id') if isinstance(plugin,dict) else None
if not plugin_id:raise RuntimeError('No installed service-plugin ID')
form=api('GET','/api/v1/service/access/voucher/form',tenant,query={'service_plugin_id':plugin_id})
assert 'base_url' in json.dumps(form) and 'password' in json.dumps(form), 'actual platform voucher form missing required fields'
print('Platform service plugin registry & voucher form OK')
root=pathlib.Path(__file__).resolve().parent
statefile='p051-bound-ids.json'
try: state=read_private(statefile)
except FileNotFoundError: state={}
def persist(task,values):
    state.setdefault(task,{}).update(values);save_private(statefile,state)
profiles={
'mini':(18081,'channel:1',1,'aabbccddeeff',{'output':1,'active_power':0,'energy_import':123.45,'energy_returned':15,'voltage':230.5,'current':1.2,'frequency':50}),
'pro2':(18082,'channel:2',2,'aabbccddeeff',{'output':0,'active_power':-640,'energy_import':24.69,'energy_returned':3,'voltage':230.5,'current':1.2,'frequency':50}),
'optout':(18084,'channel:1',2,'aabbccddee11',{'output':1,'active_power':0,'energy_import':12.345,'energy_returned':1.5,'voltage':230.5,'current':1.2,'frequency':50}),
}
def unit(key):
    if key=='output': return ''
    if key.endswith('active_power'): return 'W'
    if 'energy' in key: return 'kWh'
    if key.endswith('voltage'): return 'V'
    if key.endswith('current'): return 'A'
    if key=='frequency': return 'Hz'
    raise AssertionError('unknown model field')
for task,(port,component,count,mac,expected) in profiles.items():
    profile_name=task
    cfg={'base_url':f'http://172.31.219.240:{port}','username':'admin','password':'lab-sonoff-password','interval_seconds':10,'timeout_seconds':8}
    voucher=json.dumps(cfg,separators=(',',':'))
    persist(task,{'voucher':voucher})  # private runner-only state; never logged/uploaded
    current=state.get(task,{})
    if not current.get('access_id'):
        a=api('POST','/api/v1/service/access',tenant,{'name':'TP819-LAB-'+task,'service_plugin_id':plugin_id,'voucher':voucher},headers={'Idempotency-Key':'tp819-lab-p051-'+task+'-access'})
        persist(task,{'access_id':a['id']});print(task,'Created tenant service access',a['id'])
    current=state[task]
    discovered=api('GET','/api/v1/service/access/device/list',tenant,query={'voucher':voucher,'page':1,'page_size':10})
    records=discovered.get('list',[]) if isinstance(discovered,dict) else []
    assert len(records)==count,(task,'actual device discovery count mismatch')
    expected_remote=mac+'/'+component
    hits=[r for r in records if json.loads(r['protocol_config']).get('remote_id')==expected_remote]
    assert len(hits)==1 and len(set(r.get('device_number') for r in records))==count
    device=hits[0]
    identity=json.loads(device['protocol_config'])
    assert device.get('device_number') and identity.get('device_number')==device['device_number']
    assert set(identity)=={'device_number','remote_id'} and 'lab-sonoff-password' not in device['protocol_config']
    print(task,'Actual platform discovered external ID',device['device_number'],'remote ID',json.loads(device['protocol_config']).get('remote_id'))
    if not current.get('template_id'):
        t=api('POST','/api/v1/device/template',tenant,{'name':'TP819-LAB-'+task+'-'+profile_name,'description':'Synthetic lab fixture; no real equipment; control requires dual opt-in'})
        if isinstance(t,dict) and t.get('id'):tid=t['id']
        else:
            items=api('GET','/api/v1/device/template',tenant,query={'name':'TP819-LAB-'+task+'-'+profile_name,'page':1,'page_size':10})
            hits=[x for x in items['list'] if x.get('name')=='TP819-LAB-'+task+'-'+profile_name]
            assert len(hits)==1
            tid=hits[0]['id']
        persist(task,{'template_id':tid})
        for key in expected:
            field={'data_identifier':key,'data_name':key,'unit':unit(key),'data_type':'Number','read_write_flag':'R','description':''}
            api('POST','/api/v1/device/model/telemetry',tenant,{**field,'device_template_id':tid})
        params=json.dumps([{'data_identifier':'value','data_name':'Power','param_type':'Boolean','data_type':'Boolean'}],separators=(',',':'))
        api('POST','/api/v1/device/model/commands',tenant,{'device_template_id':tid,'data_identifier':'set_power','data_name':'Set power','params':params,'description':'Synthetic manual binary relay state only'})
        print(task,'Created actual monitored Thing Model with explicit binary command',tid)
    current=state[task]
    if not current.get('config_id'):
        new=api('POST','/api/v1/device_config',tenant,{'name':'TP819-LAB-'+task+'-config','device_type':'1','protocol_type':'MQTT','device_conn_type':'B','device_template_id':current['template_id']})
        assert isinstance(new,dict) and new.get('id'),'config create did not give ID'
        persist(task,{'config_id':new['id']});print(task,'Created device template/config',new['id'])
    current=state[task]
    if not current.get('device_id'):
        binding_protocol={**identity,'control_enabled':task!='optout'}
        result=api('POST','/api/v1/device/service/access/batch',tenant,{'service_access_id':current['access_id'],'device_list':[{'device_name':'TP819-LAB-'+task,'device_number':device['device_number'],'device_config_id':current['config_id'],'protocol_config':json.dumps(binding_protocol,separators=(',',':'))}]})
        # API returns device rows; save only IDs, never vouchers.
        if isinstance(result,list) and len(result)==1:d=result[0]
        else:
            rows=api('GET','/api/v1/device/list',tenant,query={'name':'TP819-LAB-'+task,'page':1,'page_size':10})
            hits=[r for r in rows['list'] if r.get('name')=='TP819-LAB-'+task]
            assert len(hits)==1
            d=hits[0]
        assert d.get('id')
        detail=api('GET','/api/v1/device/detail/'+d['id'],tenant)
        assert detail.get('device_number') and detail['device_number']!=device['device_number']
        assert detail.get('tenant_id') and json.loads(detail['protocol_config'])==binding_protocol
        persist(task,{'device_id':d['id'],'device_number':device['device_number'],'actual_device_number':detail['device_number'],'tenant_id':detail['tenant_id'],'protocol':binding_protocol,'expected':expected,'endpoint':cfg['base_url']});print(task,'Actual platform bound device',d['id'])
print('BIND COMPLETE')
