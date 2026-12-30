# On a real Ubuntu machine: the setup command, then its text console, the sign-in screen and the desktop, all through the page.
# Runs as an ordinary user who may use sudo. PW is that user's password. SHOTS is a folder for pictures.
import sys,os,subprocess,re,time,json; sys.path.insert(0,os.path.join(os.path.dirname(os.path.abspath(__file__)),'../web'))
from qa import *
import urllib.request as u, io, getpass
from PIL import Image
_until=until
def until(g,js,s=8): return _until(g,js,int(s*1000))
def wait(f,s=8):
    t=time.time()
    while time.time()-t<s:
        if f(): return True
        time.sleep(.2)
    return False
ME=getpass.getuser(); PW=os.environ['PW']; SH=os.environ.get('SHOTS','/tmp/shots'); os.makedirs(SH,exist_ok=True)
sh=lambda c,t=120: subprocess.run(['bash','-c',c],capture_output=True,text=True,timeout=t)
with sync_playwright() as p:
    g=page(p,1280,900); login(g)
    r=g.evaluate("async()=>api('/api/installer/link',{name:'ubuntu vm'})"); code=r['linux'].split('/l/')[1].split(' ')[0]
    r=sh(f"curl -fsSL http://localhost:8791/l/{code} | bash"); ok('without root the command says so','needs root' in r.stdout,r.stdout+r.stderr)
    r=sh(f"curl -fsSL http://localhost:8791/l/{code} | sudo bash",180); ok('the setup command',r.returncode==0 and 'Done.' in r.stdout,r.stdout+r.stderr); print(r.stdout)
    H="allHosts.find(h=>h.name==='ubuntu vm')"; ok('it is on the dashboard',until(g,f"(loadHosts(),{H}?.online)",30),sh('sudo neiner-remote log; systemctl status neiner-remote').stdout[-3000:]); print(g.evaluate(f"JSON.stringify({H}.info)"))
    ok('   runs as a service, also after a restart',sh('systemctl is-enabled neiner-remote; systemctl is-active neiner-remote').stdout.split()==['enabled','active'])
    r=sh('ls -ld /var/lib/neiner-remote; sudo ls -l /var/lib/neiner-remote/config.json; cat /var/lib/neiner-remote/config.json'); ok('   its key is for root only','drwx------ ' in r.stdout and '-rw------- ' in r.stdout and 'Permission denied' in r.stderr,r.stdout+r.stderr)
    r=sh(f"curl -fsSL http://localhost:8791/l/{code} | sudo bash",180); ok('   running the command again does no harm',r.returncode==0,r.stdout+r.stderr); until(g,f"(loadHosts(),{H}?.online)",30)
    print(sh('sudo neiner-remote screentest').stdout)
    n=[0]
    def snap(name):
        n[0]+=1; b=g.evaluate("(()=>{const m=MEDIA;const c=document.createElement('canvas');c.width=mediaW()||8;c.height=mediaH()||8;c.getContext('2d').drawImage(m,0,0);return c.toDataURL('image/png')})()"); import base64; b=base64.b64decode(b.split(',')[1]); open(f'{SH}/{os.uname().release.split("-")[0]}_{n[0]:02d}_{name}.png','wb').write(b); im=Image.open(io.BytesIO(b)).convert('RGB')
        if name!='x' and name!='b4': q=im.copy(); q.thumbnail((900,900)); o=io.BytesIO(); q.save(o,'JPEG',quality=45); print(f'SHOT {n[0]:02d}_{name} '+base64.b64encode(o.getvalue()).decode()) # pictures from the log, for whoever can't get at the artifacts
        return im
    def differ(a,b): 
        if a.size!=b.size: return 1
        a=a.resize((160,100)).tobytes(); b=b.resize((160,100)).tobytes(); return sum(abs(x-y)>24 for x,y in zip(a,b))/len(a)
    def quiet(s=20): # until the picture holds still
        a=snap('x'); n[0]-=1
        for _ in range(s):
            g.wait_for_timeout(1000); b=snap('x'); n[0]-=1
            if differ(a,b)<.002: return b
            a=b
        return a
    US=dict(zip('~!@#$%^&*()_+{}|:"<>?',"`1234567890-=[]\\;',./")) # like a person: Playwright sends capitals without their Shift
    def typ(t):
        for ch in t:
            if ch=='\n': g.keyboard.press('Enter')
            elif ch.isupper() or ch in US: g.keyboard.press('Shift+'+(('Key'+ch) if ch.isupper() else {'`':'Backquote','-':'Minus','=':'Equal','[':'BracketLeft',']':'BracketRight','\\':'Backslash',';':'Semicolon',"'":'Quote',',':'Comma','.':'Period','/':'Slash'}.get(US[ch],'Digit'+US[ch])))
            else: g.keyboard.press(ch if ch!=' ' else 'Space')
    # text console
    g.evaluate("closeAllDialogs()"); g.evaluate(f"startSession({H})"); ok('connects',until(g,"S.connected",40),sh('sudo neiner-remote log').stdout[-2500:]); ok('   a picture',until(g,"mediaW()>300",20),g.evaluate("[S.info,WC.dec]")); g.evaluate("closeAllDialogs()"); g.wait_for_timeout(2500)
    ask=lambda: g.evaluate("async()=>{const o=window.__ot||(window.__ot=onTyping);let r=null;onTyping=m=>{if(m.n===Kb.asked)r=m.on};ctl({cmd:'typing?',id:Kb.asked=(Kb.asked||0)+1});for(let i=0;i<60&&r===null;i++)await sleep(50);onTyping=o;return r}")
    ok('   which is a place to type',ask()==True)
    a=snap('console'); ok('   of the text console',g.evaluate("S.info.text")==True and sum(max(q)>90 for q in a.getdata())>200,g.evaluate("S.info"))
    g.mouse.click(640,450); typ(ME+'\n'); g.wait_for_timeout(2500); typ(PW+'\n'); g.wait_for_timeout(5000); typ('clear; echo "Typed: $((6*7)) ~/[x]" > /tmp/tty_ok; ls -la /etc | head -30\n'); ok('   signed in there and typed a command',wait(lambda:os.path.exists('/tmp/tty_ok') and 'Typed: 42 ~/[x]' in open('/tmp/tty_ok').read(),15)); g.wait_for_timeout(1500); b=snap('console_in'); ok('   and it shows',differ(a,b)>.01,differ(a,b))
    print('stats',g.evaluate("S.hstats")); g.evaluate("disconnect()"); 
    if os.environ.get('DESKTOP')!='1': done()
    # the sign-in screen
    print('starting the desktop'); sh('sudo systemctl start gdm3 || sudo systemctl start gdm',90); g.wait_for_timeout(25000); print(sh('loginctl; sudo neiner-remote screentest').stdout)
    g.evaluate("loadHosts()"); g.wait_for_timeout(1500); g.evaluate(f"startSession({H})"); ok('the sign-in screen: connects',until(g,"S.connected&&mediaW()>300",40),sh('sudo neiner-remote log').stdout[-2500:]); g.evaluate("closeAllDialogs()"); a=quiet(); snap('greeter'); ok('   it is a desktop now, not text',g.evaluate("S.info.text")==False,g.evaluate("S.info"))
    g.mouse.move(640,450); g.mouse.move(600,430); g.wait_for_timeout(500)
    g.keyboard.press('Enter'); g.wait_for_timeout(3500); snap('greeter_user'); typ(PW); g.wait_for_timeout(800); snap('greeter_pw'); g.keyboard.press('Enter')
    on=lambda:any(f'Type={t}' in sh(f"for s in $(loginctl list-sessions --no-legend|awk '{{print $1}}'); do loginctl show-session $s -p Type -p Name; done").stdout and ME for t in ('wayland','x11')) and sh(f"pgrep -u {ME} gnome-shell").stdout.strip()!=''
    ok('   signed in by typing the password',wait(on,60),sh('loginctl list-sessions').stdout); g.wait_for_timeout(20000); g.evaluate("S.connected")
    until(g,"S.connected&&mediaW()>300",40); b=quiet(); snap('desktop'); ok('   the desktop shows',differ(a,b)>.05,differ(a,b)); print(sh(f'pgrep -u {ME} -a gnome-shell; sudo neiner-remote screentest').stdout)
    g.keyboard.press('Escape'); g.wait_for_timeout(1500)
    # a terminal by keyboard, a command in it, a window by mouse
    g.keyboard.press('Control+Alt+KeyT'); ok('   Ctrl+Alt+T opens a terminal',wait(lambda:sh(f'pgrep -u {ME} -f "gnome-terminal|ptyxis"').stdout.strip()!='',25)); g.wait_for_timeout(5000); snap('terminal'); g.mouse.move(640,420); g.wait_for_timeout(600); a1=ask(); g.mouse.move(640,8); g.wait_for_timeout(900); a2=ask(); drawn=g.evaluate("(S.shape?.w||1)<4"); print('   the pointer is part of the picture here:',drawn); ok('   over it is a place to type, over the bar at the top is none',a2==False and (a1==True or drawn),(a1,a2,drawn))
    typ('echo "Shift & symbols: {ok} \\"q\\" $((3*9))" > /tmp/gui_ok; ls -la /usr/bin | head -200\n'); ok('   typed into it',wait(lambda:os.path.exists('/tmp/gui_ok') and open('/tmp/gui_ok').read()=='Shift & symbols: {ok} "q" 27\n',20),os.path.exists('/tmp/gui_ok') and open('/tmp/gui_ok').read()); g.wait_for_timeout(1500); c=snap('typed')
    g.evaluate("sendText('echo typed-é-ü > /tmp/uni_ok\\n')"); ok('   text from a phone, with accents',wait(lambda:os.path.exists('/tmp/uni_ok') and open('/tmp/uni_ok').read()=='typed-é-ü\n',10),os.path.exists('/tmp/uni_ok') and open('/tmp/uni_ok').read())
    g.evaluate("()=>{Prefs.set('clipAuto',true)}"); r=g.evaluate("(async()=>{const t='echo pasted > /tmp/paste_ok\\n';pushClip(t);try{await clipThere(t);return 'clip'}catch(e){return e.message}})()"); print('paste went by',r)
    if r=='clip': g.keyboard.press('Control+Shift+KeyV')
    ok('   pasting',wait(lambda:os.path.exists('/tmp/paste_ok'),10))
    big='x=7 Yes; '*90; g.evaluate("t=>clipThere(t).catch(()=>0)&&pushClip(t)","cat > /tmp/big_ok <<'E'\n"+(big+'\n')*3+"E\n")
    ok('   a long paste, whole',wait(lambda:os.path.exists('/tmp/big_ok') and open('/tmp/big_ok').read()==(big+'\n')*3,45),os.path.exists('/tmp/big_ok') and len(open('/tmp/big_ok').read())); g.wait_for_timeout(1000)
    b4=snap('b4'); g.mouse.move(640,500); g.mouse.wheel(0,-600); g.wait_for_timeout(1200); s=snap('wheel'); ok('   the wheel scrolls',differ(b4,s)>.01,differ(b4,s))
    # the mouse: a page that writes down where it was clicked
    open('/tmp/click.py','w').write('''import gi;gi.require_version("Gtk","3.0")
from gi.repository import Gtk
w=Gtk.Window();w.fullscreen();e=Gtk.EventBox();w.add(e);f=open("/tmp/clicks","w")
def on(_,v): f.write("%d %d %d\\n"%(v.x_root,v.y_root,v.button));f.flush()
def sz(_,a): open("/tmp/winsize","w").write("%d %d"%(a.width,a.height))
e.connect("button-press-event",on);w.connect("size-allocate",sz);w.show_all();Gtk.main()
'''); typ('python3 /tmp/click.py\n'); wait(lambda:os.path.exists('/tmp/winsize'),20); g.wait_for_timeout(4000); W,Hh=map(int,open('/tmp/winsize').read().split()); print('window',W,Hh,g.evaluate("[S.info.w,S.info.h]"))
    want=[]
    for x,y,btn in ((.1,.1,'left'),(.5,.5,'right'),(.93,.9,'left'),(.02,.97,'middle')):
        q=g.evaluate("([x,y])=>{const{cr}=layout();return[(cr.x+x*cr.w),(cr.y+y*cr.h)]}",[x,y]); g.mouse.move(*q); g.wait_for_timeout(120); g.mouse.click(*q,button=btn); g.wait_for_timeout(400); want.append((x*W,y*Hh,{'left':1,'middle':2,'right':3}[btn]))
    g.wait_for_timeout(800); got=[tuple(map(int,l.split())) for l in open('/tmp/clicks')] if os.path.exists('/tmp/clicks') else []; snap('clicks'); ok('   clicks land where they are aimed',len(got)==4 and all(abs(a[0]-b[0])<=3 and abs(a[1]-b[1])<=3 and a[2]==b[2] for a,b in zip(got,want)),(got,want))
    # ---- the real app, a real browser, and a line that is made bad on purpose
    sh('sudo pkill -f /tmp/click.py; sudo pkill -f update-notifier; sudo pkill -f update-manager'); g.wait_for_timeout(1500) # the offer of a newer Ubuntu would take the keys
    open('/tmp/far.py','w').write('''import gi,time;gi.require_version("Gtk","3.0")
from gi.repository import Gtk,GLib
w=Gtk.Window();w.fullscreen();a=Gtk.DrawingArea();w.add(a);f=open("/tmp/keys","w");n=[0]
def draw(_,c):
    c.set_source_rgb(1,1,1);c.paint();c.set_source_rgb(0,0,0);c.set_font_size(15);k=n[0]*4
    for i in range(52): c.move_to(12,i*16-k%16+14);c.show_text(("line %d  the quick brown fox jumps over the lazy dog 0123456789 "%(i+k//16))*2)
def step(): n[0]+=1;a.queue_draw();return True
def key(_,v): f.write("%d %.4f\\n"%(v.keyval,time.time()));f.flush()
a.connect("draw",draw);w.connect("key-press-event",key);GLib.timeout_add(16,step);w.show_all();open("/tmp/far_up","w").write("x");Gtk.main()
'''); typ('python3 /tmp/far.py\n'); ok('something that moves',wait(lambda:os.path.exists('/tmp/far_up'),20)); g.wait_for_timeout(2500)
    print(sh('sudo modprobe sch_netem || (sudo apt-get install -yq linux-modules-extra-$(uname -r) && sudo modprobe sch_netem); lsmod | grep netem').stdout[-200:])
    def line(how): sh('sudo tc qdisc del dev lo root'); r=sh('sudo tc qdisc add dev lo root netem '+how) if how else None; return not r or r.returncode==0 or print(r.stderr)
    g.evaluate("""()=>{window.seenAt=[];let l=-1;const f=()=>{if(WC.stat.painted!==l){l=WC.stat.painted;seenAt.push(performance.now())}requestAnimationFrame(f)};f();window.popups=0;new MutationObserver(()=>{if(!$('overlay').hidden&&S.connected)popups++}).observe($('overlay'),{attributes:true,attributeFilter:['hidden']})}""")
    import statistics
    for name,how,rtt,share in (('a perfect line','',0,.65),('a far one that loses 1%','delay 72ms loss 1% rate 20mbit limit 400',144,.7),('a poor one: 5 Mbit/s, 3% lost, uneven','delay 40ms 8ms loss 3% rate 5mbit limit 120',80,.35)):
        g.evaluate("disconnect()"); g.wait_for_timeout(1500)
        if not line(how): ok('the line can be made bad',False); break
        t0=time.time(); g.evaluate(f"startSession({H})"); c=until(g,"S.connected&&WC.stat.painted>0",30); ttc=time.time()-t0; g.evaluate("closeAllDialogs()"); g.wait_for_timeout(5000); g.mouse.click(640,450); g.wait_for_timeout(1000) # a new window doesn't get the keys by itself here
        open('/tmp/keys','a').close(); k0=len(open('/tmp/keys').read().split('\n'))-1; g.evaluate("seenAt=[];popups=0"); sent=[]; fps=[]
        for i in range(90):
            ch=chr(97+i%26); sent.append((ord(ch),time.time())); g.keyboard.press(ch); g.wait_for_timeout(110)
            if i%9==8: fps.append(g.evaluate("[S.hstats?.fps||0,S.hstats?.target||0]"))
        g.wait_for_timeout(1500); t=g.evaluate("[seenAt,popups,S.forceTrack,WC.stat.dropped,S.stats.rtt,Quick.n,Log.cur.mends||0]"); ks=[l.split() for l in open('/tmp/keys').read().split('\n')[k0:] if l]
        at=t[0]; gaps=[b-a for a,b in zip(at,at[1:])]; secs=(at[-1]-at[0])/1000 if len(at)>1 else 1; seen=len(at)/secs; out=statistics.mean(f[0] for f in fps); late=sorted((float(k[1])-s[1])*1000 for k,s in zip(ks,sent)); froze=sum(x for x in gaps if x>150)/10/secs
        print(f'   FAR {name}: connected in {ttc:.1f} s, the PC sends {out:.0f} a second, seen {seen:.0f}, frozen {froze:.0f}% of the time, longest gap {max(gaps or [0]):.0f} ms, a key arrives after {late[len(late)//2] if late else -1:.0f} ms, slowest tenth {late[len(late)*9//10] if late else -1:.0f}, worst {late[-1] if late else -1:.0f}; popups {t[1]}, dropped {t[3]}, rtt {t[4]}, target {fps[-1][1]:.0f}')
        ok(f'{name}: connects',c,ttc); ok('   every key once and in order',[int(k[0]) for k in ks]==[s[0] for s in sent],(len(ks),len(sent)))
        ok('   nearly all pictures are seen',seen>=out*share,(seen,out)); ok('   no "connection lost" over the picture, and no needless search for another way',t[1]==0 and not t[2] and not t[6],t[1:]); ok('   keys do not wait for lost ones',bool(late) and late[len(late)*9//10]<rtt/2+(60 if rtt<100 else 90),late[-12:])
    line('')
    sh('pkill -f /tmp/far.py'); g.wait_for_timeout(1500); typ('python3 /tmp/click.py\n'); g.wait_for_timeout(3000)
    print('stats',g.evaluate("S.hstats"),g.evaluate("S.stats")); r=sh("ps -C neiner-remote -o pcpu,rss --no-headers; sudo neiner-remote log | tail -30"); print(r.stdout)
    g.evaluate("disconnect()"); g.wait_for_timeout(2500)
    def cmdrun(c,arg=None,secs=60): return g.evaluate("([n,c,a,s])=>{const h=allHosts.find(h=>h.name===n);return runAndWait(h.id,c,{arg:a,secs:s}).then(r=>r,e=>'ERR '+e.message)}",['ubuntu vm',c,arg,secs])
    c=cmdrun('checkup',None,180); print(c); ok('checkup',c[:1]=='{'); r=cmdrun('peek'); ok('a look from the dashboard',r.startswith('data:image/jpeg'),r[:200]); r=cmdrun('message','Hello from the test'); ok('a message shows up',r=='shown',r); r=cmdrun('lock'); ok('lock',r=='locked',r); g.wait_for_timeout(9000); print('   while locked:',sh('sudo neiner-remote screentest').stdout)
    lit=lambda im: sum(max(q)>40 for q in im.resize((160,100)).convert('RGB').getdata())/16000
    g.evaluate(f"startSession({H})"); until(g,"S.connected&&mediaW()>300",40); quiet(); k=q0=snap('locked'); ok('   the lock screen shows, also when the desktop had switched the screen off',lit(k)>.02 and not g.evaluate('S.info.text'),(lit(k),sh('sudo neiner-remote log | tail -12').stdout)); g.keyboard.press('Enter'); g.wait_for_timeout(2500); typ(PW+'\n'); g.wait_for_timeout(5000); ok('   and unlocked through the lock screen',sh(f"for s in $(loginctl list-sessions --no-legend|awk '{{print $1}}'); do loginctl show-session $s -p LockedHint -p Type; done").stdout.count('LockedHint=yes')==0); k=snap('unlocked'); ok('   the windows are back',differ(q0,k)>.2,(differ(q0,k),lit(k))); g.evaluate("disconnect()"); g.wait_for_timeout(1000)
    ok('no script errors',not errs(g),errs(g)); L=sh('sudo neiner-remote log; sudo journalctl -u neiner-remote --no-pager | tail -40').stdout; ok('no crash','panic' not in L and 'fatal error' not in L and 'SIG' not in L,L[-2500:])
    r=sh('sudo neiner-remote uninstall; ls /opt /var/lib | grep neiner; systemctl status neiner-remote 2>&1 | head -2'); ok('taken off without a trace','removed' in r.stdout and 'neiner-remote\n' not in r.stdout and 'could not be found' in r.stdout,r.stdout+r.stderr)
done()
