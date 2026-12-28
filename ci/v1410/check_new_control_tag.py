#!/usr/bin/env python3
"""Anonymous public GHCR preflight: do not overwrite even a candidate tag."""
import json,urllib.request,urllib.parse,urllib.error,re,sys,time
repo='thingspanel/thingspanel-connector-sonoff-local'
tag=sys.argv[1]
assert re.fullmatch(r'candidate-control-1\.0\.2-[a-f0-9]{40}',tag)
def fetch(req):
    for pause in (0,1,3):
        time.sleep(pause)
        try:return urllib.request.urlopen(req,timeout=30)
        except urllib.error.HTTPError as e:
            if e.code not in (429,500,502,503,504):raise
            last=e
        except Exception as e:last=e
    raise last
q=urllib.parse.urlencode({'service':'ghcr.io','scope':'repository:'+repo+':pull'})
with fetch('https://ghcr.io/token?'+q) as r:token=json.load(r)['token']
req=urllib.request.Request(f'https://ghcr.io/v2/{repo}/manifests/{tag}',headers={'Authorization':'Bearer '+token,'Accept':'application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json'})
try:
    with fetch(req) as r:
        raise AssertionError('candidate tag already exists; no overwrite')
except urllib.error.HTTPError as e:
    if e.code != 404:raise
print('PASS exact candidate tag absent',tag)
