# Updates on a real machine with systemd: a good one goes in by itself, a crashing, a deaf, a forged and a foreign one don't stay.
# V is the folder tests/linux/versions.sh filled, REL the one srv.mjs hands out as the release (REL_DIR).
import sys,os,subprocess,shutil,time; sys.path.insert(0,os.path.join(os.path.dirname(os.path.abspath(__file__)),'../web'))
from qa import *
V,REL=os.environ['V'],os.environ['REL']; _until=until
def until(g,js,s=8): return _until(g,js,int(s*1000))
sh=lambda c,t=200: subprocess.run(['bash','-c',c],capture_output=True,text=True,timeout=t)
def offer(name,man=None):
    shutil.copy(f'{V}/{name}',REL+'/neiner-remote-linux-amd64'); shutil.copy(f'{V}/{man or name}.json',REL+'/manifest-linux.json')
log=lambda: sh('sudo neiner-remote log').stdout
seed.seed(); os.makedirs(REL,exist_ok=True); offer('old')
with sync_playwright() as p:
    g=page(p,1200,860); login(g)
    c=g.evaluate("async()=>(await api('/api/installer/link',{name:'updater'})).linux"); code=c.split('/l/')[1].split(' ')[0]
    r=sh(f"curl -fsSL http://localhost:8791/l/{code} | sudo bash"); ok('the older version is set up',r.returncode==0,r.stdout+r.stderr)
    H="allHosts.find(h=>h.name==='updater')"; ver=lambda v,s: until(g,f"(loadHosts(),{H}?.online&&{H}.info.version==='{v}')",s)
    ok('   and on the dashboard',ver('0.4.90',30),log()[-1500:])
    def ask(): g.evaluate(f"runAndWait({H}.id,'check-update',{{secs:20}}).catch(e=>e.message)")
    offer('new'); ask(); ok('a new version goes in by itself',ver('0.5.90',90),log()[-2500:]); time.sleep(3); ok('   and is confirmed','update confirmed (0.4.90 -> 0.5.90)' in log(),log()[-1500:])
    ok('   the service is the new file',sh('neiner-remote version').stdout.strip().endswith('0.5.90'),sh('neiner-remote version').stdout)
    for name,man,v,why in (('good','forged','9.0.0','signature INVALID'),('good','windows','0.8.0',"isn't for Linux"),('old','good','0.8.0','hash mismatch')):
        offer(name,man); n=log().count(why); ask(); t=time.time()
        while time.time()-t<60 and log().count(why)<=n: time.sleep(1)
        ok(f'{man} manifest with {name}: refused',log().count(why)>n and sh('neiner-remote version').stdout.strip().endswith('0.5.90'),log()[-1200:])
    for name,v,s in (('crash','0.6.0',120),('deaf','0.7.0',150)):
        offer(name); ask(); t=time.time(); went=False
        while time.time()-t<90 and not went: went='swapped to '+v in log(); time.sleep(1)
        ok(f'{name}: it went in',went,log()[-1500:]); t=time.time()
        while time.time()-t<s and 'undone' not in sh('sudo cat /var/lib/neiner-remote/nr-rolledback').stdout: time.sleep(1)
        print(f'   undone after {time.time()-t:.0f} s'); ok('   the version before is back',ver('0.5.90',40),log()[-2500:]+sh('sudo journalctl -u neiner-remote -n 40 --no-pager').stdout)
        n=log().count('staged '+v); ask(); time.sleep(20); ok('   and the bad one is not tried again',log().count('staged '+v)==n and ver('0.5.90',10),log()[-1500:])
    offer('good'); ask(); ok('the next good one goes in',ver('0.8.0',90),log()[-2000:]); ok('   with the marks of the bad one gone',sh('sudo ls /var/lib/neiner-remote/nr-rolledback').returncode!=0)
    g.evaluate(f"startSession({H})"); until(g,"S.connected",40); offer('good'); ok('it still connects after all that',g.evaluate("S.connected"),log()[-1500:])
    r=sh('sudo neiner-remote uninstall'); ok('off again',r.returncode==0 and not os.path.exists('/opt/neiner-remote'),r.stdout+r.stderr)
done()
