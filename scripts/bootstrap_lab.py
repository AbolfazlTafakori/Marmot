"""Exercise the actual Linux SSH installer on an internal Docker network.
Requires a trusted local Ubuntu image with openssh-server, systemd-analyze,
flock and openssl. No privileged containers or published ports. The service
manager is simulated, while sshd, unit validation, HTTPS, nodes and traffic
are real. Pass the Linux binary and the local SSH image as arguments.
"""
import json
from pathlib import Path
import secrets
import subprocess
import sys
import time
import uuid


def docker(*args, data=b''):
    return subprocess.run(['docker', *args], input=data, stdout=subprocess.PIPE,
                          check=True, timeout=220).stdout


def shell(host, script, data=b''):
    return docker('exec', '-i', host, 'sh', '-ec', script, data=data)


# Docker's unprivileged PID namespace has no system manager. Validate the
# real service and emulate only its filesystem and startup contract.
manager = b"""#!/bin/sh
set -eu
case "$1" in
 show) echo not-found ;;
 daemon-reload) ;;
 enable|start)
   if test "$1" = start && test -f /tmp/break-upgrade; then rm /tmp/break-upgrade; exit 1;fi
   unit=/etc/systemd/system/marmot-fleet.service
   systemd-analyze verify "$unit" >/tmp/verify 2>&1 || { cat /tmp/verify; exit 1; }
   if test -f /tmp/fail-start; then exit 1; fi
   if grep -q MARMOT_GENERATION=supervise "$unit"; then export MARMOT_GENERATION=supervise; fi
   export CREDENTIALS_DIRECTORY=/opt/marmot-fleet
   export MARMOT_FLEET_URL=$(sed -n 's/^Environment=MARMOT_FLEET_URL=//p' "$unit")
   if test -f /opt/marmot-fleet/assets.tar && tar -tf /opt/marmot-fleet/assets.tar | grep -qx units; then
     export MARMOT_FLEET_PROFILES=1
     export MARMOT_MANAGED_UNITS="$(tar -xOf /opt/marmot-fleet/assets.tar units)"
     export MARMOT_NATIVE_UNITS="$MARMOT_MANAGED_UNITS"
   fi
   export SSL_CERT_FILE=/tmp/ca.pem
   dir="/var/lib/private/marmot-$(cat /opt/marmot-fleet/attempt)"
   mkdir -p "$dir"
   cd "$dir"
   /opt/marmot-fleet/init
   nohup /opt/marmot-fleet/marmot run -config node.toml 9>&- </dev/null >/tmp/node.log 2>&1 &
   echo $! >/tmp/pid ;;
 is-active) kill -0 "$(cat /tmp/pid)" ;;
 disable|stop) if test -f /tmp/pid; then
   pid=$(cat /tmp/pid)
   kill "$pid" || true
   for i in $(seq 1 200); do
     test -e "/proc/$pid/status" && ! grep -q '^State:.*Z' "/proc/$pid/status" || break
     sleep 0.05
   done
   test ! -e "/proc/$pid/status" || grep -q '^State:.*Z' "/proc/$pid/status"
   rm /tmp/pid
 fi ;;
 *) exit 1 ;;
esac
"""

client = b"""import http.cookiejar,json,ssl,urllib.request,sys,time
op=urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
 urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile='/tmp/ca.pem')))
base=sys.argv[1]
csrf=''
def request(path,body=None):
 data=json.dumps(body).encode() if body else None
 req=urllib.request.Request(base+'/api/v1/'+path,data,{'Content-Type':'application/json','X-CSRF-Token':csrf})
 with op.open(req,timeout=180) as resp:return json.load(resp)
csrf=request('auth/login',{'username':'owner','password':open('/tmp/pass').read().strip()})['csrfToken']
plan=request('fleet/bootstrap')
if 'cutover' in sys.argv:
 draft=plan['plans'][0]
 draft['tunnels']=draft['tunnels'][:1]
 draft['tunnels'][0]['services'][0]['targetPort']=26001
 result=request('fleet/bootstrap',dict(id='lab',revision=plan['revision'],reconfigure=draft))
 print('cutover',result,flush=True)
 assert result['stage']=='ready' and request('fleet/bootstrap')['plans'][0]==draft
 sys.exit(0)
if 'membership' in sys.argv or 'livemembers' in sys.argv:
 original = plan['plans'][0]
 def replace(snapshot, draft):
  result=request('fleet/bootstrap',dict(id='lab',revision=snapshot['revision'],reconfigure=draft))
  print('membership',result,flush=True)
  assert result['stage']=='ready',result
  after=request('fleet/bootstrap')
  assert not after['pending'] and after['plans'][0]==draft
  return after
 def keys():
  return {n['id']:n['publicKey'] for n in request('fleet')['nodes']}
 before=keys()
 if 'livemembers' in sys.argv:
  fresh=dict(id='fourth',ip=sys.argv[-1],sshPort=22)
  if 'entryadd' in sys.argv:
   replace(plan,dict(original,entries=original['entries']+[fresh]))
   assert before.items()<=keys().items()
   sys.exit(0)
  if 'entryremove' in sys.argv:
   replace(plan,dict(original,entries=original['entries'][:1]))
   assert keys()=={i:k for i,k in before.items() if i!='fourth'}
   sys.exit(0)
  expanded=replace(plan,dict(original,exits=original['exits']+[fresh]))
  added=keys()
  assert added.keys()==before.keys()|{'fourth'} and before.items()<=added.items()
  print('live add verified',flush=True)
  replace(expanded,dict(original,exits=[fresh]))
  assert keys()=={i:added[i] for i in ('entry','fourth')}
  print('live removal verified',flush=True)
  sys.exit(0)
 reduced=replace(plan,dict(original,exits=original['exits'][:1]))
 assert keys()=={i:k for i,k in before.items() if i!='backup'}
 replace(reduced,original)
 restored=keys()
 assert restored.keys()==before.keys() and before['backup']!=restored['backup']
 assert all(restored[i]==before[i] for i in ('primary','entry'))
 print('verified removal, reenrollment and unchanged retained keys')
 sys.exit(0)
if 'reconfigure' in sys.argv:
 new=dict(plan['plans'][0],services=[dict(id='second',listenPort=25001,targetPort=26000,protocol='tcp')],
          tunnels=[dict(id='blue',routing='balanced',services=[dict(id='app',listenPort=25002,targetPort=26000,protocol='tcp')])])
 body=dict(id='lab',revision=plan['revision'],reconfigure=new)
 result=request('fleet/bootstrap',body)
 print(result,flush=True)
 if 'conflict' in sys.argv:
  assert result=={'stage':'verify','host':'entry'},result
  after=request('fleet/bootstrap')
  assert not after['pending'] and after['revision']==plan['revision'] and after['plans']==plan['plans']
  sys.exit(0)
 assert result['stage']=='ready',result
 after=request('fleet/bootstrap')
 assert after['revision']!=plan['revision'] and after['plans'][0]==new
 try: request('fleet/bootstrap',body)
 except urllib.error.HTTPError as e: assert e.code==409
 else: raise AssertionError('stale plan accepted')
 sys.exit(0)
if 'settled' in sys.argv:
 for _ in range(110):
  if not request('fleet/bootstrap')['pending']:break
  time.sleep(1)
 else: raise AssertionError('renewal still pending')
 sys.exit(0)
if 'upgrade' in sys.argv:
 for _ in range(80):
  nodes=request('fleet')['nodes']
  if len(nodes)==3 and all(n['state']=='fresh' for n in nodes) and not plan['pending']:break
  time.sleep(1)
  plan=request('fleet/bootstrap')
 assert plan['candidate']!=plan['installed']['lab']
result=request('fleet/bootstrap',{'id':'lab','revision':plan['revision'],'upgrade':'upgrade' in sys.argv})
if 'busy' in sys.argv:
 assert result=={'stage':'drain','host':'primary'},result
 final=request('fleet/bootstrap')
 assert not final['pending'] and final['installed']==plan['installed']
 print('verified busy rollback')
 sys.exit(0)
if 'broken' in sys.argv:
 assert result=={'stage':'upgrade','host':'backup'},result
 assert not request('fleet/bootstrap')['pending']
 print('verified upgrade rollback')
 sys.exit(0)
print(result,flush=True)
if 'fail' in sys.argv:
 assert result=={'stage':'start','host':'entry'},result
 assert not request('fleet')['nodes']
 sys.exit(0)
assert result['stage']=='ready',result
assert request('fleet/bootstrap')['installed']['lab']==plan['candidate']
nodes=request('fleet')['nodes']
assert len(nodes)==3 and all(n['state']=='fresh' for n in nodes)
"""


def main():
    binary, image = sys.argv[1:3]
    mode = sys.argv[3] if len(sys.argv)>3 else "tcp+udp"
    network = 'marmot-install-' + uuid.uuid4().hex[:10]
    hosts = []
    secondary = None
    docker('network', 'create', '--internal', network)
    try:
        for i in range(5 if 'livemembers' in sys.argv else 4):
            host = network + str(i)
            docker('run', '-d', '--name', host, '--pull=never', '--network', network,
                   '--entrypoint', '/bin/sleep', image if i else 'golang:1.27', '900')
            hosts.append(host)
        control, entry, first, spare = hosts[:4]
        ips = [docker('inspect', '-f', '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}',
                      h).decode().strip() for h in hosts]
        url = 'https://' + ips[0] + ':7443'
        controller_binary = sys.argv[sys.argv.index('--controller') + 1] if '--controller' in sys.argv else binary
        docker('cp', str(Path(controller_binary).resolve()), control + ':/tmp/marmot')
        if controller_binary != binary:
            docker('cp', str(Path(binary).resolve()), control + ':/tmp/base')
        else:
            shell(control, 'ln /tmp/marmot /tmp/base')
        shell(control, "cd /tmp; chmod 755 marmot; ssh-keygen -q -t ed25519 -N '' -f id; "
              f"openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 "
              f"-subj /CN=lab -addext subjectAltName=IP:{ips[0]} -keyout key.pem -out ca.pem")
        key = shell(control, 'cat /tmp/id.pub')
        ca = shell(control, 'cat /tmp/ca.pem')
        known = b''
        for host, ip in zip(hosts[1:], ips[1:]):
            shell(host, 'mkdir -p /run/systemd/system /run/sshd /root/.ssh; '
                  'chmod 700 /root/.ssh; cat >/root/.ssh/authorized_keys; chmod 600 /root/.ssh/authorized_keys', key)
            shell(host, 'cat >/tmp/ca.pem', ca)
            shim = manager
            if 'upgrade' in sys.argv and 'live' not in sys.argv:
                # Model a legacy installation without the supervisor.
                shim = shim.replace(b'export MARMOT_GENERATION=supervise', b'rm -f /opt/marmot-fleet/current')
            shell(host, 'cat >/usr/bin/systemctl; chmod 755 /usr/bin/systemctl', shim)
            pub = shell(host, "ssh-keygen -q -t ed25519 -N '' -f /tmp/host; "
                        "/usr/sbin/sshd -h /tmp/host -o PasswordAuthentication=no -o PermitRootLogin=prohibit-password "
                        "-E /tmp/ssh.log; cat /tmp/host.pub")
            known += ip.encode() + b' ' + pub
        shell(control, 'cat >/tmp/known', known)
        digest = shell(control, "sha256sum /tmp/base").decode().split()[0]
        nodes = [dict(id=name, ip=ip, sshPort=22)
                 for name, ip in zip(['entry', 'primary', 'backup'], ips[1:])]
        inv = dict(controller=url, binary='/tmp/base', sha256=digest, identity='/tmp/id',
                   knownHosts='/tmp/known', plans=[dict(id='lab', mode=mode, entries=nodes[:1], exits=nodes[1:],
                   transportPort=24000, listenPort=25000, targetPort=26000)])
        if 'cutover' in sys.argv:
            inv['plans'][0]['tunnels'] = [
                dict(id=name, services=[dict(id='app', listenPort=port, targetPort=26000)])
                for name, port in [('blue',25001),('red',25002)]]
        if 'multipath' in sys.argv:
            assert mode == 'tcp+udp'
            docker('network', 'create', '--internal', network + '-data')
            secondary = network + '-data'
            for node, server in zip(nodes, hosts[1:]):
                docker('network', 'connect', secondary, server)
                networks = json.loads(docker('inspect', server))[0]['NetworkSettings']['Networks']
                node['dataIPs'] = [node['ip'], networks[secondary]['IPAddress']]
            inv['plans'][0].update(extraModes=['tls'], routing='standby',
                                   lanes=dict(active=3, warm=1, ready=1, adaptive=True))
            nodes[2].update(modes=['tcp', 'udp'], lanes=dict(active=2, warm=1, ready=1, adaptive=True))

            def check_paths(extended=False):
                script = b"""import glob,json,socket,os
with socket.socket(socket.AF_UNIX) as c:
 meters = glob.glob('/var/lib/private/marmot-*/.plane-*/.meter')
 c.connect(max(meters,key=os.path.getmtime))
 with c.makefile() as f: st=json.load(f)
 groups = {}
 for p in st['Peers']:
  sessions = p['Sessions'] or []
  assert all(s['ID'].split(':')[0] in EXPECTED for s in sessions)
  sessions = [s for s in sessions if s['ID'].startswith(PREFIX)]
  groups[p['ID']] = max(([x['Meta'] for x in s['Paths'] or []
                          if not x['Draining'] and not x['Suspect']]
                          for s in sessions),key=len,default=[])
 print(json.dumps(groups))
"""
                names = ['lab', 'blue'] if 'reconfigure' in sys.argv or extended else ['lab']
                if 'cutover' in sys.argv:
                    names = ['lab', 'blue'] if extended else ['lab', 'blue', 'red']
                for name in names:
                    probe = script.replace(b'EXPECTED', repr(names).encode()).replace(b'PREFIX', repr(name + ':').encode())
                    for _ in range(25):
                        paths = json.loads(shell(entry, 'python3 -', probe))
                        if all(len(paths.get(k, [])) >= count for k,count in [('primary',4),('backup',3)]):
                            break
                        time.sleep(1)
                    print('Observed paths', paths, flush=True)
                    for i, count in [(1,4),(2,3)]:
                        group = paths[nodes[i]['id']]
                        assert len(group) >= count
                        assert {x['Transport'] for x in group} == ({'tcp','udp','tls'} if i == 1 else {'tcp','udp'})
                        assert {x['Local'].rsplit(':',1)[0] for x in group} == set(nodes[0]['dataIPs'])
                        assert {x['Remote'].rsplit(':',1)[0] for x in group} == set(nodes[i]['dataIPs'])
                        if i == 2:
                            assert all(x['Transport'] != 'tls' for x in group)
                print('QA MULTIPATH PASS', flush=True)
        shell(control, 'cat >/tmp/plan', json.dumps(inv).encode())
        shell(control, 'umask 077; cat >/tmp/pass', secrets.token_urlsafe(24).encode()+b'\n')
        shell(control, 'cat >/tmp/check.py', client)
        cfg = b'[node]\nid="controller"\nidentity_key_file="/tmp/key"\n[api]\nlisten="0.0.0.0:7443"\ndata_dir="/tmp/data"\ntls_cert="/tmp/ca.pem"\ntls_key="/tmp/key.pem"\n'
        shell(control, 'cd /tmp; cat >config; ./marmot keygen -out key >/dev/null; '
              './marmot admin create -config config -username owner <pass', cfg)
        docker('exec', '-d', control, 'sh', '-ec',
               'cd /tmp; echo $$ >/tmp/panel-pid; export MARMOT_BOOTSTRAP=/tmp/plan; exec ./marmot run -config config >/tmp/node.log 2>&1')
        time.sleep(2)
        if 'crash' in sys.argv:
            docker('exec','-d',control,'sh','-ec','python3 /tmp/check.py '+url+' >/tmp/aborted 2>&1')
            for _ in range(90):
                if shell(first, 'if test -f /opt/marmot-fleet/identity.key; then echo ready; fi').strip():
                    break
                time.sleep(0.3)
            else:
                raise AssertionError('no in-progress operation')
            shell(control,'kill -KILL "$(cat /tmp/panel-pid)"')
            time.sleep(1)
            docker('exec','-d',control,'sh','-ec',
                   'cd /tmp; echo $$ >/tmp/panel-pid; export MARMOT_BOOTSTRAP=/tmp/plan; exec ./marmot run -config config >/tmp/node.log 2>&1')
            for _ in range(60):
                if shell(first, 'if test -f /opt/marmot-fleet.failed-*/attempt; then echo restored; fi').strip():
                    break
                time.sleep(1)
            else:
                raise AssertionError('recovery incomplete')
            time.sleep(2)
            for host in hosts[1:]:
                shell(host,'test ! -e /opt/marmot-fleet')
            print('verified automatic rollback after controller process kill')
        shell(entry, 'touch /tmp/fail-start')
        print('injected start failure', shell(control, 'python3 /tmp/check.py ' + url + ' fail').decode())
        for host in hosts[1:4]:
            shell(host, 'test ! -e /etc/systemd/system/marmot-fleet.service; '
                  'test ! -e /opt/marmot-fleet; ls /opt/marmot-fleet.failed-*/attempt >/dev/null')
        shell(entry, 'rm /tmp/fail-start')
        print(shell(control, 'python3 /tmp/check.py ' + url).decode())
        if 'membership' in sys.argv:
            print(shell(control,'python3 /tmp/check.py '+url+' membership').decode())
            shell(spare,'test -f /opt/marmot-fleet.detached-*/attempt; test -f /opt/marmot-fleet/attempt')
        if 'reconfigure' in sys.argv:
            print(shell(control,'python3 /tmp/check.py '+url+' reconfigure').decode())
        if secondary:
            check_paths()
        live = 'live' in sys.argv
        if live:
            for host in (control, first, spare):
                shell(host, 'cat >/tmp/probe.py', Path(__file__).with_name('generation_probe.py').read_bytes())
            for host in (first, spare):
                docker('exec','-d',host,'python3','/tmp/probe.py','server')
            time.sleep(1)
            if 'reconfigure' in sys.argv:
                for port in (25001, 25002):
                    shell(control, f'PROBE_PORT={port} python3 /tmp/probe.py {ips[1]} fresh')
                print('verified added service and second tunnel')
            docker('exec','-d',control,'sh','-ec','python3 /tmp/probe.py '+ips[1]+' >/tmp/flow 2>&1')
            for _ in range(12):
                time.sleep(1)
                if shell(control,'tail -1 /tmp/flow').strip().isdigit():
                    break
            else:
                raise AssertionError(shell(control,'cat /tmp/flow'))
            if 'pressure' in sys.argv:
                shell(entry, 'cat >/tmp/fleet_pressure.py', Path(__file__).with_name('fleet_pressure.py').read_bytes())
                docker('exec', '-d', entry, 'sh', '-ec',
                       'cd /tmp; python3 -u fleet_pressure.py >/tmp/load 2>&1')
                for _ in range(25):
                    time.sleep(1)
                    if b'LOAD READY' in shell(entry, 'cat /tmp/load'):
                        break
                else:
                    raise AssertionError(shell(entry, 'cat /tmp/load'))
            if 'liveentry' in sys.argv:
                fourth = hosts[4]
                command = 'python3 /tmp/check.py '+url+' livemembers '
                before = [shell(h,'cat /tmp/pid') for h in hosts[1:4]]
                print('entry add',shell(control,command+'entryadd '+ips[4]).decode())
                docker('exec','-d',control,'sh','-ec',
                       'FRESH_HOST='+ips[1]+' python3 /tmp/probe.py '+ips[4]+' >/tmp/entry-flow 2>&1')
                for _ in range(15):
                    time.sleep(1)
                    if shell(control,'tail -1 /tmp/entry-flow').strip().isdigit():
                        break
                else:
                    raise AssertionError(shell(control,'cat /tmp/entry-flow'))
                print('entry remove',shell(control,command+'entryremove '+ips[4]).decode())
                assert before == [shell(h,'cat /tmp/pid') for h in hosts[1:4]]
                shell(fourth,'test -f /opt/marmot-fleet/retiring')
                # New connections on the retired address must cross the authenticated hop.
                shell(control,'python3 /tmp/probe.py '+ips[4]+' fresh')
                docker('exec','-d',control,'sh','-ec',
                       'RELEASE=/tmp/release-redirect FRESH_HOST='+ips[1]+' python3 /tmp/probe.py '+ips[4]+' >/tmp/redirect 2>&1')
                # Recovery must resume retirement, never restore this member.
                shell(control,'kill -KILL "$(cat /tmp/panel-pid)"')
                docker('exec','-d',control,'sh','-ec',
                       'cd /tmp; export MARMOT_BOOTSTRAP=/tmp/plan; exec ./marmot run -config config >/tmp/restart.log 2>&1')
                time.sleep(3)
            elif 'livemembers' in sys.argv:
                fourth = hosts[4]
                shell(fourth, 'cat >/tmp/probe.py', Path(__file__).with_name('generation_probe.py').read_bytes())
                docker('exec','-d',fourth,'python3','/tmp/probe.py','server')
                before = [shell(h,'cat /tmp/pid') for h in hosts[1:4]]
                print(shell(control,'python3 /tmp/check.py '+url+' livemembers '+ips[4]).decode())
                assert shell(entry,'cat /tmp/pid') == before[0]
                assert any(shell(h,'cat /tmp/pid 2>/dev/null || true')==pid for h,pid in zip(hosts[2:4],before[1:]))
                shell(control, 'python3 /tmp/probe.py '+ips[1]+' fresh')
            if 'cutover' in sys.argv:
                for host in (control, first, spare):
                    shell(host, 'cat >/tmp/cut.py', Path(__file__).with_name('cutover_probe.py').read_bytes())
                for host in (first,spare):
                    docker('exec','-d',host,'python3','/tmp/cut.py','server')
                docker('exec','-d',control,'sh','-ec',f'python3 /tmp/cut.py {ips[1]} hold >/tmp/held 2>&1')
                for _ in range(20):
                    time.sleep(.5)
                    if b'HELD' in shell(control,'cat /tmp/held'):
                        break
                else:
                    raise AssertionError(shell(control,'cat /tmp/held'))
                before = [shell(h,'cat /tmp/pid') for h in hosts[1:]]
                print(shell(control,'python3 /tmp/check.py '+url+' cutover').decode())
                assert before == [shell(h,'cat /tmp/pid') for h in hosts[1:]]
                print(shell(control,f'python3 /tmp/cut.py {ips[1]} verify').decode())
                shell(control,'touch /tmp/cutover-done')
                for _ in range(20):
                    time.sleep(.5)
                    if b'PRESERVED' in shell(control,'cat /tmp/held'):
                        break
                else:
                    raise AssertionError(shell(control,'cat /tmp/held'))
                print(shell(control,'cat /tmp/held').decode())
            if 'liveplan' in sys.argv:
                before = [shell(h,'cat /tmp/pid') for h in hosts[1:]]
                if 'conflict' in sys.argv:
                    docker('exec','-d',entry,'python3','-c',
                           "import os,socket,time; s=socket.create_server(('127.0.0.1',25001)); open('/tmp/blocker','w').write(str(os.getpid())); time.sleep(240)")
                    for _ in range(25):
                        if shell(entry,'test ! -s /tmp/blocker || echo bound').strip():
                            break
                        time.sleep(.2)
                    else:
                        raise AssertionError('port blocker not ready')
                    previous = [shell(h,'cat /opt/marmot-fleet/current') for h in hosts[1:]]
                    print('live conflict rollback', shell(control,'python3 /tmp/check.py '+url+' reconfigure conflict').decode())
                    assert previous == [shell(h,'cat /opt/marmot-fleet/current') for h in hosts[1:]]
                    shell(control, f'python3 /tmp/probe.py {ips[1]} fresh')
                    shell(entry, 'kill "$(cat /tmp/blocker)"')
                    print('verified original service after rejected extension')
                print('live extension', shell(control,'python3 /tmp/check.py '+url+' reconfigure').decode())
                assert before == [shell(h,'cat /tmp/pid') for h in hosts[1:]]
                for port in (25001, 25002):
                    shell(control, f'PROBE_PORT={port} python3 /tmp/probe.py {ips[1]} fresh')
                if secondary:
                    check_paths(True)
                print('verified live listener extension without restart')
        if 'renew' in sys.argv:
            def fingerprint():
                return shell(first,'sha256sum /opt/marmot-fleet/assets.tar').split()[0]
            leaf = 'tar -xOf /opt/marmot-fleet/assets.tar cert.pem | openssl x509 -noout '
            if 'normal-lifetime' in sys.argv:
                previous = [shell(h, leaf + '-fingerprint -sha256') for h in (first, spare)]
                for h in (first, spare):
                    shell(h, 'if ' + leaf + '-checkend 2592000; then exit 1;fi')
                shell(control, 'touch /tmp/normal-lifetime')
            before=fingerprint()
            for _ in range(120):
                if fingerprint()!=before:break
                time.sleep(1)
            else:raise AssertionError('certificate rotation never ran')
            shell(control,'python3 /tmp/check.py '+url+' settled')
            assert fingerprint()!=before, 'renewal rolled back'
            if 'normal-lifetime' in sys.argv:
                for h, old in zip((first, spare), previous):
                    assert shell(h, leaf + '-fingerprint -sha256') != old
                    shell(h, leaf + '-checkend 2592000')
                print('both renewed leaves outlive the 30 day window')
            print('verified automatic certificate rotation')
        if 'upgrade' in sys.argv:
            if '--candidate' in sys.argv:
                candidate = Path(sys.argv[sys.argv.index('--candidate') + 1]).resolve()
                docker('cp', str(candidate), control + ':/tmp/candidate')
            else:
                shell(control, 'cd /tmp; cp marmot candidate; printf x >>candidate')
            inv['binary']='/tmp/candidate'
            inv['sha256']=shell(control,'sha256sum /tmp/candidate').decode().split()[0]
            shell(control,'cat >/tmp/plan; kill -KILL "$(cat /tmp/panel-pid)"',json.dumps(inv).encode())
            docker('exec','-d',control,'sh','-ec','cd /tmp; echo $$ >/tmp/panel-pid; export MARMOT_BOOTSTRAP=/tmp/plan; exec ./marmot run -config config >/tmp/node.log 2>&1')
            time.sleep(2)
            if not live:
                shell(spare,'touch /tmp/break-upgrade')
                print(shell(control,'python3 /tmp/check.py '+url+' upgrade broken').decode())
            assert shell(spare,'sha256sum /opt/marmot-fleet/marmot').decode().split()[0]==digest
            if 'crash' in sys.argv:
                docker('exec','-d',control,'sh','-ec','python3 /tmp/check.py '+url+' upgrade >/tmp/restart 2>&1')
                for _ in range(90):
                    if shell(spare,'sha256sum /opt/marmot-fleet/marmot').decode().split()[0]==inv['sha256']:
                        break
                    time.sleep(0.5)
                else:
                    raise AssertionError('candidate never activated')
                shell(control,'kill -KILL "$(cat /tmp/panel-pid)"')
                time.sleep(1)
                docker('exec','-d',control,'sh','-ec',
                       'cd /tmp; MARMOT_BOOTSTRAP=/tmp/plan ./marmot run -config config >/tmp/node.log 2>&1')
                for _ in range(90):
                    if shell(spare,'sha256sum /opt/marmot-fleet/marmot').decode().split()[0]==digest:
                        break
                    time.sleep(1)
                else:
                    raise AssertionError('rollback after controller crash failed')
                print('verified previous binary after interrupted upgrade')
            if 'hold' in sys.argv:
                # Keep the same TCP connection through the primary while a
                # standby is replaced, then release it only after drain starts.
                docker('exec','-d',first,'openssl','s_server','-accept','127.0.0.1:26000',
                       '-nocert','-quiet','-rev','-psk','abcd','-tls1_2')
                time.sleep(1)
                docker('exec','-d',control,'sh','-ec',
                       f'(while ! test -f /tmp/release; do echo marmot; sleep 0.2; done) | '
                       f'openssl s_client -connect {ips[1]}:25000 -quiet -psk abcd -tls1_2 -no_ign_eof >/tmp/beats 2>/dev/null')
                time.sleep(2)
                def count():
                    return int(shell(control,'grep -c tomram /tmp/beats || true'))
                assert count()>0, 'initial connection failed'
                if 'busy' in sys.argv:
                    start = time.monotonic()
                    before = count()
                    print(shell(control, 'python3 /tmp/check.py ' + url + ' upgrade busy').decode())
                    assert time.monotonic() - start >= 60
                    for host in hosts[1:]:
                        assert shell(host, 'sha256sum /opt/marmot-fleet/marmot').decode().split()[0] == digest
                    shell(first, 'test -z "$(find /opt/marmot-fleet -name \'candidate-*\' -print -quit)"')
                    beats = count()
                    time.sleep(2)
                    assert beats > before and count() > beats, 'busy rollback dropped connection'
                docker('exec','-d',control,'sh','-ec',
                       'python3 /tmp/check.py '+url+' upgrade >/tmp/outcome 2>&1')
                for _ in range(135):
                    if shell(first, 'pgrep -f "^./marmot drain " || true').strip():break
                    time.sleep(1)
                else:raise AssertionError('primary never reached drain')
                initial=count()
                time.sleep(4)
                assert count()>initial+3, 'active stream interrupted'
                assert shell(first,'sha256sum /opt/marmot-fleet/marmot').decode().split()[0]==digest
                shell(control,'touch /tmp/release')
                print('verified uninterrupted heartbeats during upgrade drain')
                for _ in range(160):
                    if b"'stage': 'ready'" in shell(control,'cat /tmp/outcome'):break
                    time.sleep(1)
                else:raise AssertionError(shell(control,'tail -n 3 /tmp/outcome'))
            else:
                print('rolling upgrade',shell(control,'python3 /tmp/check.py '+url+' upgrade').decode())
            for h in hosts[1:]:
                assert shell(h,'sha256sum /opt/marmot-fleet/marmot').decode().split()[0]==inv['sha256']
            if secondary:
                check_paths('liveplan' in sys.argv or 'cutover' in sys.argv)
            if 'cutover' in sys.argv:
                print(shell(control,f'python3 /tmp/cut.py {ips[1]} verify').decode())
            if 'liveplan' in sys.argv:
                for port in (25001, 25002):
                    shell(control, f'PROBE_PORT={port} python3 /tmp/probe.py {ips[1]} fresh')
        if live and 'repeat' in sys.argv:
            def totals():
                script = b"""import json,socket,glob
with socket.socket(socket.AF_UNIX) as c:
 c.connect(glob.glob('/var/lib/private/marmot-*/.totals')[0])
 with c.makefile() as f: st=json.load(f)
 assert st['Ports'][0]['ActiveTCP'] and st['Ports'][0]['ActiveUDP']
 assert sum(s['Streams'] for p in st['Peers'] for s in p['Sessions'] or []) >= 2
 print(sum(p['BytesSent'] for p in st['Peers']))
"""
                return int(shell(entry, 'python3 -',script))
            sent=totals()
            for expected in (2,1):
                shell(control, 'printf y >>/tmp/candidate')
                inv['sha256']=shell(control,'sha256sum /tmp/candidate').decode().split()[0]
                shell(control,'cat >/tmp/plan; kill -KILL "$(cat /tmp/panel-pid)"',json.dumps(inv).encode())
                docker('exec','-d',control,'sh','-ec','cd /tmp; echo $$ >/tmp/panel-pid; export MARMOT_BOOTSTRAP=/tmp/plan; exec ./marmot run -config config >/tmp/node.log 2>&1')
                time.sleep(3)
                print('repeated upgrade',shell(control,'python3 /tmp/check.py '+url+' upgrade').decode())
                now=totals()
                assert now>sent, (sent,now)
                sent=now
                for h in hosts[1:]:
                    assert shell(h,'head -1 /opt/marmot-fleet/node.toml').strip()==f'# fleet-slot={expected}'.encode()
                print('verified shared slot',expected,'and cumulative bytes',sent)
        if live:
            time.sleep(3)
            shell(control,'touch /tmp/release')
            time.sleep(2)
            result=shell(control,'tail -4 /tmp/flow')
            print(result.decode())
            assert b'PASS' in result, 'traffic interrupted'
            if 'pressure' in sys.argv:
                shell(entry, 'touch /tmp/release')
                for _ in range(25):
                    time.sleep(1)
                    output = shell(entry, 'cat /tmp/load')
                    if b'QA PRESSURE' in output:
                        print(output.decode())
                        break
                else:
                    raise AssertionError(output)
            if 'liveplan' in sys.argv:
                for host in (entry, first, spare):
                    stats = shell(host, 'cat /proc/net/udp /proc/net/udp6').decode().splitlines()
                    losses = [(line.split()[1], int(line.split()[-1])) for line in stats
                              if line.split()[-1].isdigit() and int(line.split()[-1])]
                    print('UDP socket drops', host, losses)
            if 'livemembers' in sys.argv:
                retired = (first,spare)
                if 'liveentry' in sys.argv:
                    result = shell(control,'tail -4 /tmp/entry-flow')
                    print('retiring entry',result.decode())
                    assert b'PASS' in result
                    retired = (hosts[4],)
                    shell(control,'python3 /tmp/probe.py '+ips[4]+' fresh')
                    for _ in range(70):
                        if shell(control,'if python3 /tmp/probe.py '+ips[4]+' fresh 2>/dev/null; then echo ready;fi').strip()!=b'ready':
                            break
                        time.sleep(2)
                    else:
                        raise AssertionError('redirect grace never ended')
                    shell(retired[0],'test -f /opt/marmot-fleet/retiring')
                    shell(control,'touch /tmp/release-redirect')
                    time.sleep(2)
                    result = shell(control,'tail -4 /tmp/redirect')
                    print('redirected TCP and UDP after grace',result.decode())
                    assert b'PASS' in result
                for _ in range(90):
                    if all(shell(h,'test ! -e /opt/marmot-fleet && ls /opt/marmot-fleet.detached-*/attempt || true').strip() for h in retired):
                        print('retired after drain', len(retired))
                        shell(control,'python3 /tmp/probe.py '+ips[1]+' fresh')
                        return
                    time.sleep(2)
                raise AssertionError('retirement pending')
            shell(first, 'pkill -KILL -x marmot || true')
            for _ in range(10):
                if shell(control,'if python3 /tmp/probe.py '+ips[1]+' once 2>/dev/null; then echo ready;fi').strip():
                    print('verified backup traffic')
                    return
                time.sleep(.3)
            raise AssertionError('missing backup echo')
        for h in ((spare,) if "hold" in sys.argv else (first, spare)):
            docker('exec', '-d', h, 'openssl', 's_server', '-accept', '127.0.0.1:26000',
                   '-nocert', '-quiet', '-rev', '-psk', 'abcd', '-tls1_2')
        time.sleep(1)
        def probe():
            return shell(control, f"(echo marmot; sleep 1) | timeout 6 openssl s_client -connect {ips[1]}:25000 "
                    "-quiet -psk abcd -tls1_2 -no_ign_eof 2>/dev/null || true")
        if b'tomram' not in probe():
            raise AssertionError('missing echo')
        print(mode, 'verified entry to exit traffic')
        shell(first, 'kill -KILL "$(cat /tmp/pid)"')
        for _ in range(5):
            if b'tomram' in probe():
                print('verified new connection with primary offline')
                break
        else:
            raise AssertionError('missing backup echo')
    except Exception:
        for h in hosts:
            print(shell(h, 'tail -n 10 /tmp/flow /tmp/node.log /tmp/verify /tmp/ssh.log 2>/dev/null || true').decode(errors='replace'))
        raise
    finally:
        for h in reversed(hosts):
            docker('rm', '-f', '-v', h)
        if secondary:
            docker('network', 'rm', secondary)
        docker('network', 'rm', network)


if __name__ == '__main__':
    main()
