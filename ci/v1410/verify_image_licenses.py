#!/usr/bin/env python3
import json,pathlib,hashlib,tempfile,subprocess,sys
root=pathlib.Path(sys.argv[1]);d=json.loads((root/'stock-archive-evidence.json').read_text())
sources={x:'/licenses/'+x for x in ('LICENSE','LICENSE_SCOPE.md','NOTICE')}
sources.update({str(p):'/licenses/third-party/'+str(p.relative_to('licenses')) for p in pathlib.Path('licenses').rglob('*') if p.is_file()})
assert b'Apache License' in pathlib.Path('LICENSE').read_bytes()
proof={}
for arch,m in d['platforms'].items():
    cid=subprocess.check_output(['docker','create','--platform','linux/'+arch,m['repo_tag']],text=True).strip();rec={}
    try:
        with tempfile.TemporaryDirectory() as td:
            dst=pathlib.Path(td)/'file'
            for src,remote in sources.items():
                subprocess.run(['docker','cp',cid+':'+remote,str(dst)],check=True,stdout=subprocess.DEVNULL)
                b=dst.read_bytes();assert b==pathlib.Path(src).read_bytes(),remote;rec[remote]={'sha256':hashlib.sha256(b).hexdigest(),'source':src};dst.unlink()
            for license in ('LICENSE','PATENTS'):
                remote='/licenses/third-party/go-build-toolchain-'+license+'.txt'
                subprocess.run(['docker','cp',cid+':'+remote,str(dst)],check=True,stdout=subprocess.DEVNULL)
                b=dst.read_bytes();assert b,remote;rec[remote]={'sha256':hashlib.sha256(b).hexdigest(),'source':'actual build toolchain'};dst.unlink()
    finally: subprocess.run(['docker','rm',cid],check=True,stdout=subprocess.DEVNULL)
    proof[arch]={'manifest':m['manifest_id'],'config':m['image_id'],'archive_sha256':m['image_archive_sha256'],'license_files':rec}
    print('PASS exact flattened public image Apache and original third-party bytes linux/'+arch,len(rec))
(root/'license-proof.json').write_text(json.dumps({'source':subprocess.check_output(['git','rev-parse','HEAD'],text=True).strip(),'image':d['public_index'],'platforms':proof},indent=2)+'\n')
