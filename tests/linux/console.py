# The Linux app against the real page and the real server code: setup command, terminal, files, health. Run as root:
#   NR_BIN=path/to/neiner-remote python3 console.py       (the server is tests/web/srv.mjs on port 8790)
import sys,os,subprocess,tempfile,re; sys.path.insert(0,os.path.join(os.path.dirname(os.path.abspath(__file__)),'../web'))
from qa import *
import time,json
import urllib.request as u, urllib.error
BIN=os.environ['NR_BIN']; USER=os.environ.get('NR_USER','tester'); D=tempfile.mkdtemp(prefix='nr-'); os.chmod(D,0o755)
def get(p):
    try: return u.urlopen('http://localhost:8790'+p).read().decode()
    except urllib.error.HTTPError as e: return e.read().decode()
_until=until
def until(g,js,s=8): return _until(g,js,int(s*1000))
def wait(f,s=8):
    t=time.time()
    while time.time()-t<s:
        if f(): return True
        time.sleep(.1)
    return False
seed.seed(); proc=None
# A server full of containers: hundreds of adapters and addresses nobody can reach. The first message must stay small.
def crowd():
    dev=(subprocess.run("ip route show default | sed -n 's/.* dev \\([^ ]*\\).*/\\1/p' | head -1",shell=True,capture_output=True,text=True).stdout.strip() or 'eth0')
    b='\n'.join([f'link add br-nr{i} type bridge\nlink set br-nr{i} up\naddr add 172.31.{i}.1/24 dev br-nr{i}' for i in range(120)]+[f'addr add 10.77.{i//200}.{i%200+1}/32 dev {dev}' for i in range(600)])
    subprocess.run(['ip','-force','-batch','-'],input=b,capture_output=True,text=True); return subprocess.run(['ip','-4','-o','addr'],capture_output=True,text=True).stdout.count('\n'),dev
def uncrowd(dev): subprocess.run(['ip','-force','-batch','-'],input='\n'.join([f'link del br-nr{i}' for i in range(120)]+[f'addr del 10.77.{i//200}.{i%200+1}/32 dev {dev}' for i in range(600)]),capture_output=True,text=True)
def start():
    global proc; proc=subprocess.Popen([BIN,'agent'],env={**os.environ,'NR_DATA':D})
with sync_playwright() as p:
    g=page(p,1200,860); login(g)
    g.click('#addpc'); g.fill('#addpcName','rackbox'); g.select_option('#addpcOs','linux'); ok('Linux in the window: one button, a command',g.is_hidden('#addpcGo') and g.inner_text('#addpcLink')=='Get the command'); g.click('#addpcLink'); until(g,"$('gen').open"); cmd=g.inner_text('#gen .secret'); m=re.fullmatch(r'curl -fsSL http://\S+(/l/[A-Z2-7-]{14}) \| sudo bash',cmd); ok('   the command',m,cmd); g.evaluate("$('gen').close()")
    s=get(m[1]); f=D+'/setup.sh'; open(f,'w').write(s); r=subprocess.run(['bash','-n',f],capture_output=True,text=True); ok('   its script is sound',r.returncode==0 and 'neiner-remote-linux-' in s,r.stderr or s[:200])
    ok('   a made-up code says so',"too old" in get('/l/AAAA-BBBB-CCCC')); ok('   nothing odd gets into the script','rm' not in get('/l/%22;rm%20-rf%20;/x').lower() or 'too old' in get('/l/%22;rm'))
    code=m[1][3:]; ident='0f0f0f0f-aaaa-bbbb-cccc-'+os.urandom(6).hex(); k=json.load(u.urlopen(u.Request('http://localhost:8790/api/enroll',json.dumps(dict(code=code,id=ident)).encode(),{'content-type':'application/json'})))
    json.dump(dict(server='http://localhost:8791',key=k['key'],name=k['name'],id=ident,user=USER),open(D+'/config.json','w')); start()
    H=f"allHosts.find(h=>h.id==='{ident}')"; ok('it shows up on the dashboard',until(g,f"(loadHosts(),{H}?.online)",20)); sub=g.evaluate(f"hostSub({H})"); ok('   as what it is',re.search(r'v\d',sub) and 'signed in' not in sub,sub); ok('   with its numbers',g.evaluate(f"{H}.info.stats.memTotalGB>0&&{H}.info.stats.diskTotalGB>0"),g.evaluate(f"{H}.info")); g.screenshot(path='/tmp/shots/l_dash.png')
    def cmdrun(c,arg=None,secs=60): return g.evaluate("([id,c,a,s])=>runAndWait(id,c,{arg:a,secs:s}).then(r=>r,e=>'ERR '+e.message)",[ident,c,arg,secs])
    t=g.evaluate(f"hostRow({H}).textContent"); ok('   no Windows drive, and no alarm about a screen it never had','Free space' in t and 'C:' not in t and "isn't working" not in t,t)
    c=cmdrun('checkup',secs=120); c=json.loads(c) if c[:1]=='{' else dict(items=[],e=c); ok('checkup',len(c['items'])>=4 and any(x['k']=='disk-/' for x in c['items']),c)
    q=json.loads(cmdrun('programs')); ok('programs',any(x['exe']=='neiner-remote' or x['exe'].startswith('nrl') for x in q['programs']),[x['exe'] for x in q['programs']][:20])
    z=subprocess.Popen(['sleep','7777']); time.sleep(.3); q=json.loads(cmdrun('programs')); x=next(x for x in q['programs'] if x['exe']=='sleep'); r=cmdrun('end',json.dumps(dict(exe='sleep',ids=x['ids']))); z.poll(); ok('   end one',r.startswith('Ended') and z.wait(3) is not None,r)
    ok('run a command',cmdrun('run','echo a$((6*7)); id -u').split()==['a42','0']); r=cmdrun('run','sleep 1; exit 3'); ok('   one that fails says so','exit status 3' in r,r); ok('log','agent.log' in cmdrun('getlog','agent')); json.loads(cmdrun('history')); ok('screen test without a screen','No screen' in cmdrun('captest') or 'screen 1' in cmdrun('captest')); ok('what it cannot do it says',cmdrun('helpicon','on').startswith('ERR Linux'),cmdrun('helpicon','on'))
    g.evaluate(f"manageHost({H},'actions')"); g.wait_for_timeout(600); t=g.inner_text('#mgPane'); ok('actions speak of Linux','Run a command…' in t and 'PowerShell' not in t and 'icon on their desktop' not in t,t); g.screenshot(path='/tmp/shots/l_act.png'); g.evaluate("$('mgDlg').close()")
    # a session: no screen here, so its terminal opens by itself
    noscreen=not os.path.exists('/dev/dri'); g.evaluate(f"startSession({H})"); ok('connects',until(g,"S.connected",30),g.evaluate("[S.connected,document.querySelector('#overlay')?.innerText]"))
    if not noscreen: until(g,"S.info"); g.evaluate("closeAllDialogs(),Term.open()")
    TXT="(()=>{const b=Term.x?.buffer.active;if(!b)return'';let t='';for(let i=0;i<b.length;i++)t+=b.getLine(i).translateToString(true)+'\\n';return t})()"
    ok('   the terminal is there',until(g,"Term.shown()&&Term.id",20)); until(g,TXT+".trim().length>0",10)
    g.click('#termBox'); g.keyboard.type('echo "x$((40+2)) $(id -un) $TERM"\n'); ok('   and works, as root',until(g,TXT+".includes('x42 root xterm-256color')",10),g.evaluate(TXT)[-400:]); ok('   it offers root and the user',g.evaluate("[...$('termAs').options].map(o=>o.text).join()")=='root,'+USER,g.evaluate("[...$('termAs').options].map(o=>o.text)")); g.screenshot(path='/tmp/shots/l_term.png')
    ok('   no Windows shells to choose',g.is_hidden('#termShell')); g.keyboard.type('stty size\n'); g.wait_for_timeout(500); rows=g.evaluate("Term.x.rows+' '+Term.x.cols"); ok('   the right size',rows in g.evaluate(TXT),(rows,g.evaluate(TXT)[-200:]))
    g.keyboard.type('sleep 0.2; for i in $(seq 1 20000); do echo line$i; done; echo fin\n'); ok('   a lot of output',until(g,TXT+".includes('line20000\\nfin')",30)); tid=g.evaluate("Term.id")
    g.evaluate("S.pc.close(); autoRetry('test')"); ok('   comes back after the line broke, the same one',until(g,"S.connected&&Term.dc?.readyState==='open'&&Term.id",40) and g.evaluate("Term.id")==tid); g.wait_for_timeout(500); g.click('#termBox'); g.keyboard.type('echo again$((1+1))\n'); ok('   and goes on',until(g,TXT+".includes('again2')",10))
    g.evaluate("Term.used=false"); g.select_option('#termAs','user'); ok('   as the user',until(g,"Term.now==='user'",15)); g.wait_for_timeout(500); g.click('#termBox'); g.keyboard.type('id -un; pwd; cat /etc/shadow | head -1\n'); ok('   with no more than their rights',until(g,TXT+".includes('Permission denied')",10) and USER in g.evaluate(TXT),g.evaluate(TXT)[-300:])
    g.evaluate("window.C=[];navigator.clipboard.writeText=async t=>{C.push(t)};0"); g.keyboard.type('printf "a%.0s" $(seq 300); echo; echo done-$((2+2))\n'); until(g,TXT+".includes('done-4')",10); g.wait_for_timeout(300)
    g.click('#termCopy'); ok('   what it said can be copied',until(g,"$('gen').open&&/done-4/.test($('gen').innerText)")); g.click('#gen button:has-text("Copy the last answer")'); ok('   only the last answer, lines whole again',until(g,"C[0]==='a'.repeat(300)+'\\ndone-4'"),g.evaluate("C")); ok('   and it is closed',until(g,"!$('gen').open")); g.click('#termCopy'); g.click('#gen button:has-text("Copy all")'); ok('   or all of it',until(g,"C.length===2&&C[1].includes('id -un')"),g.evaluate("C.length")); g.click('#termBox')
    g.keyboard.type('exit\n'); ok('   its end is told',until(g,TXT+".includes('has ended')",10)); g.evaluate("Term.end()")
    # files
    g.evaluate("openBar(),S.info.version='0.5.0',Panels.open('files')"); ok('files: their home',until(g,"$('fcrumbs').innerText.includes('%s')||$('p-files').innerText.length>40"%USER,10),g.inner_text('#p-files')); g.screenshot(path='/tmp/shots/l_files.png')
    g.evaluate("closeBar()"); g.evaluate("uploadFiles([new File(['hello there'],'a b:c.txt')])"); home=os.path.expanduser('~'+USER); ok('   upload lands in the folder that is open',wait(lambda:os.path.exists(home+'/a b:c.txt') and os.path.getsize(home+'/a b:c.txt')==11,10),os.listdir(home)); st=os.stat(home+'/a b:c.txt'); import pwd; ok('   and belongs to them',st.st_uid==pwd.getpwnam(USER).pw_uid and open(home+'/a b:c.txt').read()=='hello there',st)
    RAW="(o)=>new Promise(r=>{const f=S.file,h=f.onmessage;let n=0;f.onmessage=e=>{if(typeof e.data!=='string'){n+=e.data.byteLength||e.data.size;return}const m=JSON.parse(e.data);if(m.meta)return;if(m.more)return;f.onmessage=h;r({...m,n})};f.send(JSON.stringify(o))})"
    r=g.evaluate(RAW,{'ls':'/root'}); ok("   root's folder is closed to them",'allowed' in r.get('error',''),r); r=g.evaluate(RAW,{'ls':'/etc'}); ok('   /etc is not',len(r['entries'])>10 and r['parent']=='/'); r=g.evaluate(RAW,{'get':'/etc/shadow','id':5}); ok('   secrets stay secret','allowed' in r.get('error',''),r)
    open(home+'/big.bin','wb').write(os.urandom(30<<20)); os.chmod(home+'/big.bin',0o644); r=g.evaluate(RAW,{'get':home+'/big.bin','id':6}); ok('   a 30 MB download is whole',r.get('end') and r['n']==30<<20,r); os.remove(home+'/big.bin'); os.remove(home+'/a b:c.txt')
    g.evaluate("(o)=>{S.file.send(JSON.stringify({put:'x.txt',size:2,id:9}));S.file.send(new Uint8Array([104,105]));S.file.send(JSON.stringify({end:true}))}"); ok('   without a folder it goes to Downloads',wait(lambda:os.path.exists(home+'/Downloads/x.txt'),5)); g.wait_for_timeout(1000); os.remove(home+'/Downloads/x.txt')
    r=g.evaluate(RAW,{'get':'/dev/zero','id':7}); ok('   a device is no file','ordinary' in r.get('error',''),r)
    g.evaluate("disconnect()"); g.wait_for_timeout(500)
    # the app goes away and comes back
    proc.terminate(); proc.wait(10); start(); ok('after a restart it is back',until(g,f"(loadHosts(),{H}?.online)",20)); g.evaluate(f"startSession({H})"); ok('   and can be reached',until(g,"S.connected",30)); g.evaluate("disconnect()")
    g.evaluate("disconnect()"); g.wait_for_timeout(500); n,dev=crowd()
    try:
        for i in range(3): g.evaluate(f"startSession({H})"); ok('a server with %d addresses can be reached, time %d'%(n,i+1),n>300 and until(g,"S.connected",9),[n,g.evaluate("$('ovText').textContent"),[l for l in open(D+'/agent.log') if 'addresses' in l or 'send:' in l][-3:]]); g.evaluate("disconnect()"); g.wait_for_timeout(400)
    finally: uncrowd(dev)
    # the way under a session dies: Wi-Fi to mobile, a router that forgot. A browser alone needs seven to nine seconds
    ipt=lambda c: subprocess.run(['bash','-c',c],capture_output=True,text=True)
    if ipt('iptables -L -n').returncode==0:
        g.evaluate(f"startSession({H})"); until(g,"S.connected&&S.pongAt",20); g.wait_for_timeout(2500); g.evaluate("window.pc0=S.pc"); took=[]
        for i in range(3):
            q=g.evaluate("async()=>{const r=parseStats(await S.pc.getStats());return [r.lc.port,r.rc.port]}"); t0=g.evaluate("performance.now()")
            ipt(''.join(f'iptables -I {c} -p udp --sport {a} --dport {b} -j DROP;' for c in ('INPUT','OUTPUT') for a,b in (q,q[::-1]))); t=time.time(); b=until(g,f"S.connected&&S.pongAt>{t0}+400",25); took.append(round(time.time()-t,1) if b else 99); g.wait_for_timeout(5500)
        ipt('iptables -F INPUT; iptables -F OUTPUT'); ok('the way there dies: a new one within seconds, each time',max(took)<7.5 and sorted(took)[1]<6,took); ok('   in the same session, and nothing on top of the picture',g.evaluate("S.pc===pc0&&$('overlay').hidden")); g.evaluate("disconnect()")
    ok('no script errors',not errs(g),errs(g)); proc.terminate(); proc.wait(10); L=open(D+'/agent.log').read(); ok('no crash','panic' not in L and 'fatal error' not in L,L[-1500:])
done()
