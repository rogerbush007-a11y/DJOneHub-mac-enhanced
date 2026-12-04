import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import time
import urllib.request

parser = argparse.ArgumentParser()
parser.add_argument('--authorize-adb', action='store_true')
args = parser.parse_args()
if not args.authorize_adb:
    raise SystemExit('Explicit approval for persistent module ADB authorization is required.')
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
base = 'http://127.0.0.1:7575/api/'
def request(path, body=None):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(base+path,data=data,headers={'Content-Type':'application/json'})
    with opener.open(req,timeout=25) as result:
        return json.load(result)
def at(command, sensitive=False):
    try:
        result = request('at', {'command':command}).get('response','')
        if 'ERROR' in result or not re.search(r'(?m)^OK\s*$',result.replace('\r','')):
            raise RuntimeError('Module rejected command')
        return result
    except Exception:
        if sensitive:
            raise RuntimeError('ADB authorization did not complete. No USB settings were changed.') from None
        raise
if request('calls/status').get('active'):
    raise SystemExit('A voice call is active. Stop before changing USB settings.')
commands = {'identity':'AT+CGSN','usb':'AT+QCFG="usbcfg"','usbnet':'AT+QCFG="usbnet"','ims':'AT+QCFG="ims"','volte':'AT+QCFG="volte_disable"'}
backup = {key:at(cmd) for key,cmd in commands.items()}
match = re.search(r'\+QCFG:\s*"usbcfg",([^\r\n]+)',backup['usb'],re.I)
if not match:
    raise SystemExit('USB configuration is unavailable.')
parts = [p.strip() for p in match.group(1).split(',')]
if len(parts)!=9 or [int(parts[0],0),int(parts[1],0)]!=[0x2ca3,0x4006] or parts[2:]!=['1','1','1','1','1','0','0']:
    raise SystemExit('Module configuration differs from the reviewed factory configuration.')
backup_path=Path.home()/'Library/Application Support/DJOneHub/module-backups'/('voice-before-'+time.strftime('%Y%m%d-%H%M%S')+'.json')
backup_path.parent.mkdir(mode=0o700,parents=True,exist_ok=True)
fd=os.open(backup_path,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
with os.fdopen(fd,'w') as output:
    json.dump(backup,output,ensure_ascii=False,indent=2)
challenge_response=at('AT+QADBKEY?',True)
challenge=re.search(r'(?m)^\s*\+QADBKEY:\s*([0-9]{8})\s*$',challenge_response)
if not challenge:
    raise SystemExit('Legacy authorization challenge is not supported.')
salt=challenge.group(1)
hashed=subprocess.run(['/usr/bin/openssl','passwd','-1','-salt',salt,'-stdin'],input='SH_adb_quectel\n',text=True,capture_output=True,check=True).stdout.strip()
prefix='$1$'+salt+'$'
if not hashed.startswith(prefix) or len(hashed[len(prefix):])!=22:
    raise SystemExit('Local authorization derivation failed.')
password=hashed[len(prefix):][:15]
at('AT+QADBKEY="'+password+'"',True)
del password,hashed,challenge_response,salt
print('Module ADB authorization accepted. Previous USB settings are backed up.')
target=parts[:7]+['1','1']
at('AT+QCFG="USBCFG",'+','.join(target))
print('ADB and USB Audio enabled, preserving the original USB identity and network configuration.')
readback=at('AT+QCFG="usbcfg"')
actual=re.search(r'\+QCFG:\s*"usbcfg",([^\r\n]+)',readback,re.I)
if not actual or [p.strip().lower() for p in actual.group(1).split(',')[:7]]!=[p.lower() for p in parts[:7]]:
    raise SystemExit('Configuration readback differs. Stop and inspect backup before restarting.')
print('Restarting the module to enumerate the voice interfaces.')
at('AT+CFUN=1,1')
print('Backup:',backup_path)
