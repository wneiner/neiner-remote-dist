# The whole way: a real browser opens the real page and connects to the real app on this real PC.
# Measures what a person would notice: is it sharp, how long until a key shows, does every key arrive.
import sys,os,time,json,io,base64,subprocess,statistics as st,random,threading,ctypes
sys.path.insert(0,os.path.join(os.path.dirname(__file__),'..','web')); import qa; from qa import *
from PIL import Image,ImageGrab; import numpy as np
qa.U=U=os.environ['NR_URL']; which=os.environ.get('BROWSER','chrome'); LOG=os.path.abspath('chart.log')
w8=threading.Timer(480,lambda:(print('FAIL took more than 8 minutes',flush=True),os._exit(3))); w8.daemon=True; w8.start()
SHIFTED=dict(zip('!@#$%^&*()_+{}|:"<>?~','1234567890-=[]\\;\',./`'))
def typ(g,t,delay=12): # like a person: holds Shift for capitals and signs
    held=False
    for c in t:
        up=c.isupper() or c in SHIFTED
        if up!=held: (g.keyboard.down if up else g.keyboard.up)('Shift'); held=up
        k=SHIFTED.get(c,c.lower()); g.keyboard.press('Key'+k.upper() if k.isalpha() else 'Digit'+k if k.isdigit() else 'Space' if k==' ' else dict(zip("-=[]\\;',./`",['Minus','Equal','BracketLeft','BracketRight','Backslash','Semicolon','Quote','Comma','Period','Slash','Backquote']))[k]); time.sleep(delay/1000)
    if held: g.keyboard.up('Shift')
def typed(n0): return ''.join(chr(int(l.split()[1])) for l in log()[n0-1:] if l.startswith('K ') and l.split()[1]!='0')
def log(): return open(LOG,encoding='utf-8').read().split('\n')
def psnr(a,b): m=((a.astype(float)-b.astype(float))**2).mean(); return 99.0 if m==0 else round(10*np.log10(255**2/m),1)
GRAB="""()=>{const c=document.createElement('canvas'),g=c.getContext('2d');c.width=Sharp.w||mediaW();c.height=Sharp.h||mediaH();if(!c.width)return null;g.drawImage(MEDIA,0,0,c.width,c.height);const v=c.toDataURL('image/png');if(Sharp.w)g.drawImage($('sharp'),0,0);return [v,c.toDataURL('image/png')]}"""
def dec(u): return np.array(Image.open(io.BytesIO(base64.b64decode(u.split(',')[1]))).convert('RGB'))
def pic(name,im=None): # into the log: the one place it can be looked at from anywhere
    im=(im or ImageGrab.grab()).convert('RGB'); im.thumbnail((640,640)); b=io.BytesIO(); im.save(b,'JPEG',quality=55); print(f'===JPG {name}\n'+base64.b64encode(b.getvalue()).decode()+'\n===END',flush=True)
u32=ctypes.windll.user32
class PT(ctypes.Structure): _fields_=[('x',ctypes.c_long),('y',ctypes.c_long)]
def name(h):
    b=ctypes.create_unicode_buffer(200); u32.GetWindowTextW(h,b,200); c=ctypes.create_unicode_buffer(200); u32.GetClassNameW(h,c,200); d=ctypes.c_ulong(); u32.GetWindowThreadProcessId(h,ctypes.byref(d)); return f'"{b.value}" {c.value} pid {d.value}'
u32.WindowFromPoint.restype=u32.GetAncestor.restype=u32.GetForegroundWindow.restype=ctypes.c_void_p; u32.WindowFromPoint.argtypes=[PT]; u32.GetAncestor.argtypes=[ctypes.c_void_p,ctypes.c_uint]
for f in (u32.GetWindowTextW,u32.GetClassNameW,u32.GetWindowThreadProcessId): f.argtypes=None
def top(): return ctypes.c_void_p(u32.GetForegroundWindow())
def at(x,y): return ctypes.c_void_p(u32.GetAncestor(u32.WindowFromPoint(PT(x,y)),2))
def look(g,name=None):
    t=np.array(ImageGrab.grab().convert('RGB')); x=g.evaluate(GRAB)
    if not x: return None
    v,s=dec(x[0]),dec(x[1])
    if v.shape!=t.shape: return dict(size=(v.shape,t.shape))
    keep=np.ones(t.shape[:2],bool); keep[-60:]=False # the taskbar's clock may tick between the two
    if name: Image.fromarray(s).save(f'shot-{which}-{name}.png'); Image.fromarray(v).save(f'video-{which}-{name}.png')
    return dict(video=psnr(v[keep],t[keep]),shown=psnr(s[keep],t[keep]),exact=round(100*float((s[keep]==t[keep]).all(-1).mean()),2))
with sync_playwright() as p:
    if os.path.exists(LOG): os.remove(LOG)
    chart=subprocess.Popen([sys.executable,os.path.join(os.path.dirname(__file__),'chart.py'),LOG],stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL); time.sleep(4)
    S0=[l for l in log() if l.startswith('S ')][0].split(); W,H,PX,PY=map(int,S0[1:]); print('screen',W,H,'browser',which)
    g=page(p,1500,1000,url=U); login(g); ok('the PC is in the list, online',until(g,"allHosts.some(h=>h.online&&h.name==='Real PC')",40000),g.evaluate("JSON.stringify(allHosts)"))
    g.evaluate("()=>{const a=api;window.__tl=[];api=async(p,...r)=>{const t=performance.now();const x=await a(p,...r);if(/ice|client/.test(p))__tl.push(p.slice(5)+' '+Math.round(t-__t)+'-'+Math.round(performance.now()-__t)+(x.msgs?' '+x.msgs.map(m=>m.data?.type):''));return x}}")
    g.evaluate("window.__t=performance.now()"); g.evaluate("startSession(allHosts.find(h=>h.online&&h.name==='Real PC'))")
    okc=until(g,"S.connected&&mediaW()>0&&(MEDIA!==vcanvas||WC.stat.painted>0)",30000); ms=g.evaluate("Math.round(performance.now()-window.__t)"); ok(f'a picture {ms} ms after Connect',okc and ms<20000,g.evaluate("[S.connected,mediaW(),document.body.innerText.slice(0,300)]"))
    # on a slow machine a browser that has only just started needs seconds for its own video engine; the five connects further down are the real measure
    if not okc: g.screenshot(path=f'fail-{which}.png'); chart.kill(); done()
    print('   steps:',g.evaluate("__tl.join(' | ')"))
    print('   path:',g.evaluate("({canvas:MEDIA===vcanvas,codec:WC.codec,forced:S.forceTrack,enc:S.info.encoder,hw:S.info.hw,out:[S.info.outw,S.info.outh]})"))
    # ---- sharpness of a still picture
    res=[]
    for s in (1,2,3,6): g.wait_for_timeout(1000 if s<4 else 3000); q=look(g,f'still{s}'); res.append(q); print(f'   after {s} s:',q)
    ok('a still picture becomes exact, every pixel',res[-1].get('exact',0)>99.5,res[-1]); ok('and within two seconds',max(r.get('shown',0) for r in res[:2])>32,res[:2]); ok('the video alone is as good as this kind of video gets',res[-1].get('video',0)>28.5,res[-1]) # half the color detail is lost by design: a perfect encoder reaches 29 to 31 on this chart
    if res[-1].get('video',0)>40: pic('the chart is not in front'); subprocess.run('tasklist /v /fi "sessionname ne services" /fo csv',shell=True)
    b=g.evaluate("(r=>[r.left+r.width/2,r.top+r.height*.45])(MEDIA.getBoundingClientRect())"); g.mouse.click(*b); g.wait_for_timeout(300)
    # ---- keys: from pressing one to seeing what it did
    g.evaluate("()=>{(MEDIA===vcanvas?vcanvas:video).focus()}"); g.keyboard.press('F3'); g.wait_for_timeout(500)
    g.evaluate("""([x,y])=>{const c=document.createElement('canvas');c.width=c.height=1;const g=c.getContext('2d',{willReadFrequently:true});window.__lat=[];let t0=0,last=null,sh=0;
      addEventListener('keydown',()=>{t0=performance.now()},true);
      const px=()=>{if(!mediaW())return false;const kx=mediaW()/S.info.outw||1;g.drawImage(MEDIA,x*(mediaW()/(S.info.w||mediaW())),y*(mediaH()/(S.info.h||mediaH())),1,1,0,0,1,1);return g.getImageData(0,0,1,1).data[0]>127};
      const f=()=>{if(!S.info){last=null;return requestAnimationFrame(f)}const v=px();if(last!==null&&v!==last&&t0){__lat.push(performance.now()-t0);t0=0}last=v;requestAnimationFrame(f)};f()}""",[PX,PY])
    n0=len(log()); front=[]
    for i in range(40):
        g.keyboard.press('b'); g.wait_for_timeout(180+random.random()*60); w=name(top()); w in front or front.append(w)
    bs=sum(l=='K 98 b' for l in log()[n0-1:])
    L=sorted(g.evaluate("__lat")); med=round(st.median(L)) if L else None; print('   the PC got',bs,'of the 40 keys, in front:',front); print('   key to picture:',len(L),'of 40, median',med,'ms, slowest tenth',L and round(L[int(len(L)*.9)]),'ms'); ok('a key shows up right away',len(L)>=38 and med<140,L)
    g.keyboard.press('F3'); g.wait_for_timeout(200)
    # ---- every key arrives, in order
    g.mouse.click(*b); g.wait_for_timeout(300); n0=len(log()); txt=''.join(random.choice('abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 .,;:-_!?@#$%&()=+/') for _ in range(300)); t0=time.time(); typ(g,txt); g.wait_for_timeout(1200)
    got=typed(n0); ok('300 characters typed fast arrive exactly',got==txt,(len(got),got[:80],txt[:80]))
    if got!=txt: print('   in front:',name(top())); pic('typing went elsewhere')
    # ---- Caps Lock differs between the two PCs
    def press(vk,sc): u32.keybd_event(vk,sc,0,0); u32.keybd_event(vk,sc,2,0); g.wait_for_timeout(300)
    def back(): g.evaluate("dispatchEvent(new Event('blur'))"); g.wait_for_timeout(100)
    back(); press(0x14,0x3a); n0=len(log()); typ(g,'abC'); g.wait_for_timeout(600); a=typed(n0); typ(g,'d'); g.wait_for_timeout(400); ok("Caps Lock was left on at their PC: what's typed is still right",a=='abC' and typed(n0)=='abCd',(a,typed(n0)))
    n0=len(log()); g.evaluate("()=>{for(const t of ['keydown','keyup']){const e=new KeyboardEvent(t,{code:'KeyQ',key:'Q',bubbles:true,cancelable:true});Object.defineProperty(e,'getModifierState',{value:k=>k==='CapsLock'});MEDIA.dispatchEvent(e)}}"); g.wait_for_timeout(500); a=typed(n0); typ(g,'q'); g.wait_for_timeout(500); ok('Caps Lock on here turns it on there, and off again',a=='Q' and typed(n0)=='Qq',(a,typed(n0)))
    n0=len(log()); g.evaluate("()=>{for(const k of ['é','Ж','\\ud83d','\\ude00'])MEDIA.dispatchEvent(new KeyboardEvent('keypress',{code:'',key:k,bubbles:true,cancelable:true}))}"); g.wait_for_timeout(500); ok('text from a password manager arrives',typed(n0)[:2]=='éЖ',typed(n0))
    if typed(n0)[:2]!='éЖ': print('   in front:',name(top())); pic('the letters went elsewhere')
    # ---- the terminal: a real shell in the real page
    t0=time.time(); g.evaluate("ACT.term()"); scr="Array.from({length:Term.x?.buffer.active.length||0},(_,i)=>Term.x.buffer.active.getLine(i)?.translateToString(true)||'').join('\\n')"
    ok('the terminal opens',until(g,scr+".includes('PS C:')",25000),g.evaluate("[S.info?.version,Term.dc?.readyState]")); print('   after %.1f s, as'%(time.time()-t0),g.evaluate("$('termAs').selectedOptions[0]?.textContent"))
    n1=len(log()); g.keyboard.type("'gr\u00fc\u00dfe \u20ac '+(6*7)"); g.keyboard.press('Enter'); ok('   types and answers',until(g,scr+".includes('gr\u00fc\u00dfe \u20ac 42')",8000),g.evaluate(scr)[-300:]); ok('   and nothing of it reaches their screen',len(log())==n1,log()[n1:][:5])
    g.keyboard.type('Get-ChildItem C:\\Windows | Select-Object -First 12'); g.keyboard.press('Enter'); g.wait_for_timeout(1500); pic('terminal',Image.open(io.BytesIO(g.screenshot()))); g.evaluate("Term.end()"); g.wait_for_timeout(300); g.evaluate("MEDIA.focus()")
    # ---- the mouse lands on the pixel
    box=g.evaluate("(()=>{const e=MEDIA,r=e.getBoundingClientRect(),k=Math.min(r.width/mediaW(),r.height/mediaH()),w=mediaW()*k,h=mediaH()*k;return [r.left+(r.width-w)/2,r.top+(r.height-h)/2,w,h]})()"); off=[]; slow=0
    for i in range(25):
        x,y=random.randrange(20,W-20),random.randrange(20,H-80); n0=len(log()); g.mouse.move(box[0]+(x+.5)/W*box[2],box[1]+(y+.5)/H*box[3]); g.mouse.down(); g.mouse.up()
        for k in range(40):
            g.wait_for_timeout(40); b=[l.split() for l in log()[n0-1:] if l.startswith('B ')]
            if b: break
        slow=max(slow,k)
        if not b: print('   lost at',x,y,'| on top there:',name(at(x,y)),'| in front:',name(top())); pic('lost click')
        off.append(max(abs(int(b[-1][2])-x),abs(int(b[-1][3])-y)) if b else 999)
    ok('clicks land where they should, to the pixel',max(off)<=1,off); print('   off by at most',max(off),'px, the slowest took',(slow+1)*40,'ms')
    # ---- our own banner is on their screen, not on the viewer's: it must not be in the viewer's way
    u32.FindWindowW.restype=ctypes.c_void_p; bw=ctypes.c_void_p(u32.FindWindowW('NeinerRemoteBanner',None)); R=(ctypes.c_long*4)(); u32.GetWindowRect(bw,R); R=list(R); print('   banner at',R,'shown',u32.IsWindowVisible(bw))
    def hit(x,y): g.mouse.move(box[0]+(x+.5)/W*box[2],box[1]+(y+.5)/H*box[3]); g.mouse.down(); g.mouse.up(); g.wait_for_timeout(400)
    ok('the banner is on their screen',u32.IsWindowVisible(bw) and R[2]-R[0]>150,R); c=np.array(Image.open('chart.png').convert('RGB'))[R[1]:R[3],R[0]:R[2]]; m=dec(g.evaluate(GRAB)[1])[R[1]:R[3],R[0]:R[2]]; ok('the viewer sees what is behind it',(c==m).all(-1).mean()>.99,(c==m).all(-1).mean())
    for what,x,y in (('text',R[0]+60,(R[1]+R[3])//2),('Disconnect button',R[2]-50,(R[1]+R[3])//2)):
        for i in range(3):
            n0=len(log()); hit(x,y); b=[l.split() for l in log()[n0-1:] if l.startswith('B ')]; ok(f"the viewer's click goes through the banner's {what}",len(b)==1 and abs(int(b[0][2])-x)<2,(b,name(at(x,y)))); g.wait_for_timeout((0,900,300)[i])
    ok('and the session stays',g.evaluate("S.connected&&inSession"))
    n0=len(log()); g.mouse.wheel(0,300); g.wait_for_timeout(300); ok('the wheel turns',any(l.startswith('W -') for l in log()[n0-1:]))
    # ---- movement: smooth, and sharp again right after
    g.evaluate("()=>{(MEDIA===vcanvas?vcanvas:video).focus()}"); g.keyboard.press('F2'); g.wait_for_timeout(2500); fps=[]
    for i in range(5): g.wait_for_timeout(1000); fps.append(g.evaluate("[Math.round(S.stats.fps||0),+(S.stats.mbps||0).toFixed(1),S.stats.rtt]"))
    q=look(g,'moving'); print('   their side:',g.evaluate("S.hstats")); print('   moving bars, fps/Mbps/ms:',fps,'the chart itself draws',[l[2:] for l in log() if l.startswith('R ')][1:6],'times a second',q); ok('moving things are smooth',st.median([f[0] for f in fps])>=20,fps)
    aim=g.evaluate("S.hstats.target"); ok('on a perfect line the PC does not slow itself down',aim>=10000,aim)
    g.keyboard.press('F2'); t0=time.time(); first=None
    while time.time()-t0<8:
        q=look(g)
        if first is None: first=q
        if q and q.get('exact',0)>99.5: break
        g.wait_for_timeout(150)
    if q.get('exact',0)<=99.5: print('   in front:',name(top()),'| keys:',[l for l in log() if l.startswith('K ')][-3:]); pic('still moving'); b=g.evaluate("(r=>[r.left+r.width/2,r.top+r.height*.45])(MEDIA.getBoundingClientRect())"); g.mouse.click(*b); g.wait_for_timeout(300); g.keyboard.press('F2'); g.wait_for_timeout(2500)
    ok('sharp again soon after it stops',q.get('exact',0)>99.5,q); print(f'   exact again {time.time()-t0:.1f} s after, first look',first)
    # ---- the person at the PC drags the banner away, then ends the session with it
    def person(what): # with system rights, see person.cpp
        exe=os.path.abspath(os.path.join('b','person.exe')); f=lambda *a: subprocess.run(a,capture_output=True,text=True)
        open(r'C:\person.txt','w').write(what); r=f('schtasks','/create','/f','/tn','person','/sc','once','/st','00:00','/ru','SYSTEM','/tr',f'"{exe}" go C:\\person.txt'); r2=f('schtasks','/run','/tn','person'); t0=time.time()
        while time.time()-t0<15 and 'Running' in f('schtasks','/query','/tn','person','/fo','list').stdout: g.wait_for_timeout(200)
        g.wait_for_timeout(400); return (r.stdout+r.stderr+r2.stdout+r2.stderr).strip()
    g.wait_for_timeout(1000); y0=(R[1]+R[3])//2; print('   banner lets the mouse through:',bool(u32.GetWindowLongW(bw,-20)&0x20),'| there:',name(at(R[0]+60,y0)))
    out=person(f'm {R[0]+60} {y0};d;'+';'.join(f'm {R[0]+60-k*15} {y0+k*20}' for k in range(1,11))+';u'); Q=(ctypes.c_long*4)(); u32.GetWindowRect(bw,Q); Q=list(Q); ok('the person can drag it out of the way',abs(Q[0]-(R[0]-150))<20 and abs(Q[1]-(R[1]+200))<20,(R,Q,out))
    pic('dragged'); person(f'm {Q[2]-50} {(Q[1]+Q[3])//2};d;u'); ended=until(g,"/The person at Real PC ended the session/.test($('ovText').textContent)",8000); ok('and their click on Disconnect still ends the session',ended,g.inner_text('#overlay'))
    g.evaluate("()=>{S.wasUp=true;void connect()}"); ok('   a page that comes back by itself is turned away',until(g,"/Tap Retry to ask again/.test($('ovText').textContent)",15000),g.inner_text('#overlay'))
    if not ended: g.evaluate("overlayFail('test')")
    g.click('#ovRetry'); ok('Retry connects again',until(g,"S.connected&&mediaW()>0&&WC.stat.painted>3",15000)); g.wait_for_timeout(1500)
    # ---- the app dies on the PC, the page finds its way back alone
    subprocess.run('taskkill /f /im neiner-remote.exe',shell=True,capture_output=True); t0=time.time(); until(g,"!S.connected",20000); back=until(g,"S.connected&&S.ctl?.readyState==='open'&&(MEDIA!==vcanvas||WC.stat.painted>3)",60000); ok(f'the app was killed: back by itself after {time.time()-t0:.0f} s',back)
    g.wait_for_timeout(4000); q=look(g,'after'); ok('and just as sharp',(q or {}).get('exact',0)>99.5,q)
    print('   details:',json.dumps(g.evaluate("(()=>{try{return Object.fromEntries(Object.entries(S.stats).filter(([k,v])=>typeof v!=='object'))}catch(e){return String(e)}})()")))
    ok('no script errors',not errs(g),errs(g)); g.evaluate("disconnect()"); g.wait_for_timeout(1500)
    # ---- again and again: how long from Connect to a picture
    T=[]
    for i in range(5):
        g.evaluate("()=>{window.__t=performance.now();__tl.length=0;if(!window.__sr){window.__sr=1;for(const k of ['setRemoteDescription','createAnswer','setLocalDescription']){const f=RTCPeerConnection.prototype[k];RTCPeerConnection.prototype[k]=async function(...a){const t=performance.now();const x=await f.apply(this,a);__tl.push(k+' '+Math.round(t-__t)+'-'+Math.round(performance.now()-__t));return x}}}}"); g.evaluate("startSession(allHosts.find(h=>h.online&&h.name==='Real PC'))"); until(g,"S.connected&&mediaW()>0&&(MEDIA!==vcanvas||WC.stat.painted>0)",15000); T.append(g.evaluate("Math.round(performance.now()-window.__t)")); T[-1]>700 and print('   slow:',T[-1],g.evaluate("__tl.join(' | ')")); g.evaluate("disconnect()"); g.wait_for_timeout(1200)
    print('   Connect to picture, five times:',T,'ms'); ok('connects in about a second or less, time after time',st.median(T)<1200 and max(T)<4000,T)
    # ---- no direct way at all: through a relay
    if os.environ.get('TURN_ADDR'):
        g=page(p,1500,1000,url=U,init="const R=RTCPeerConnection;window.RTCPeerConnection=function(c){return new R({...c,iceTransportPolicy:'relay'})};RTCPeerConnection.prototype=R.prototype"); login(g); until(g,"allHosts.some(h=>h.online&&h.name==='Real PC')",20000); t0=time.time(); g.evaluate("startSession(allHosts.find(h=>h.online&&h.name==='Real PC'))")
        ok('connects through a relay when nothing else works',until(g,"S.connected&&mediaW()>0&&(MEDIA!==vcanvas||WC.stat.painted>0)",20000),g.evaluate("[S.connected,document.body.innerText.slice(0,200),S.pc?.iceConnectionState]")); print(f'   after {time.time()-t0:.1f} s')
        g.wait_for_timeout(4000); q=look(g,'relay'); ok('   and is just as sharp',(q or {}).get('exact',0)>99.5,q); ok('   and says so',until(g,"S.stats.route==='relay'",5000),g.evaluate("async()=>{const p=parseStats(await S.pc.getStats());return [S.stats.route,p.lc,p.rc]}")); n0=len(log()); g.evaluate("MEDIA.focus()"); b=g.evaluate("(r=>[r.left+r.width/2,r.top+r.height*.45])(MEDIA.getBoundingClientRect())"); g.mouse.click(*b); g.wait_for_timeout(400); n0=len(log()); typ(g,'Relay 42'); g.wait_for_timeout(600); good=typed(n0)=='Relay 42'
        if not good: print('   in front:',name(top()),'| keys line:',g.evaluate("[S.keys?.readyState,S.keys?.bufferedAmount,document.activeElement?.id]"),'| log:',log()[-6:]); g.wait_for_timeout(3000); print('   3 s later:',typed(n0)); pic('relay typing')
        ok('   and typing works',good,typed(n0)); ok('   no script errors',not errs(g),errs(g)); g.evaluate("disconnect()"); g.wait_for_timeout(500)
    # ---- pictures and files on the clipboard, with this PC being both sides of it. In a browser with a window:
    # without one it has a clipboard of its own. The chart goes in front, or the keys come back to the page
    qa._b.clear(); os.environ['HEADED']='1'; g=page(p,900,600,url=U); login(g); until(g,"allHosts.some(h=>h.online&&h.name==='Real PC')",20000); g.evaluate("startSession(allHosts.find(h=>h.online&&h.name==='Real PC'))"); ok('connects from a browser with a window',until(g,"S.connected&&mediaW()>0&&S.file?.readyState==='open'",20000)); g.evaluate("closeAllDialogs()")
    for _ in range(6):
        if 'chrome' not in name(top()).lower() and 'mozilla' not in name(top()).lower(): break
        g.mouse.click(*g.evaluate("(r=>[r.left+r.width/2,r.top+r.height*.45])(MEDIA.getBoundingClientRect())")); g.wait_for_timeout(500)
    print('   in front:',name(top()))
    def sh(c):
        t0=time.time(); r=subprocess.run(['powershell','-NoProfile','-STA','-Command','$w=[Diagnostics.Stopwatch]::StartNew();Add-Type -AssemblyName System.Windows.Forms,System.Drawing;$a=$w.ElapsedMilliseconds;'+c+';[Console]::Error.Write("$a $($w.ElapsedMilliseconds)")'],capture_output=True,text=True)
        print(f'   {c[:60]}: {time.time()-t0:.1f} s, {r.stderr[-300:]}'); return r.stdout.strip()
    g.evaluate("()=>{const t0=now(),L=window.__cl=[],say=(...a)=>L.push(Math.round(now()-t0)+' '+a.join(' '));const w=navigator.clipboard.write.bind(navigator.clipboard);navigator.clipboard.write=async x=>{say('write');const r=await w(x);say('written');return r};const th=Paste.theirs;Paste.theirs=function(m){say(m.t,m.id||'',m.w||m.n);return th.call(this,m)};const sd=Paste.send;Paste.send=async function(f,p,k){say('send',f.map(f=>f.name+' '+f.size),p);const r=await sd.call(this,f,p,k);say('sent');return r}}")
    g.evaluate("()=>{window.__pf=[];addEventListener('paste',e=>__pf.push([...e.clipboardData.files].map(f=>f.type+' '+f.name+' '+f.size)),true)}")
    sh("$i=New-Object Drawing.Bitmap 211,97; $i.SetPixel(3,2,[Drawing.Color]::Red); [Windows.Forms.Clipboard]::SetImage($i)")
    ok('a picture copied there shows under Share',until(g,"$('theirRich').querySelector('img')?.naturalWidth===211",8000),g.evaluate("[S.theirs,$('theirRich').innerHTML.slice(0,300)]"))
    g.evaluate("()=>{S.sentSig=S.hereSig='';MEDIA.focus()}"); g.keyboard.press('Control+v'); ok('Ctrl+V hands the page the picture',until(g,"__pf.length&&/^image\\/png image.png/.test(__pf[0][0])",3000),g.evaluate("__pf")); ok('   and it is put on their clipboard',until(g,"S.sentSig.startsWith('211x97')",5000),g.evaluate("[S.sentSig,document.querySelector('.toast')?.innerText]"))
    ok('   whole',sh("$i=[Windows.Forms.Clipboard]::GetImage(); \"$($i.Width)x$($i.Height) $($i.GetPixel(3,2).R)\"")=='211x97 255')
    sh("Set-Clipboard -Path '"+os.path.join(os.environ['WINDIR'],'win.ini')+"'"); ok('a file copied there is named',until(g,"S.theirs?.files?.[0]?.name==='win.ini'",8000),g.evaluate("S.theirs"))
    print('   before:',sh("[Windows.Forms.Clipboard]::GetDataObject().GetFormats($false) -join ','"),g.evaluate("__cl.join(' | ')"))
    g.evaluate("()=>{S.sentSig=S.hereSig='';__pf.length=0;MEDIA.focus()}"); g.keyboard.press('Control+v'); ok('Ctrl+V hands the page the file',until(g,"__pf.length&&/win.ini/.test(__pf[0][0])",3000),g.evaluate("__pf")); ok('   and it is put on their clipboard',until(g,"S.sentSig.startsWith('win.ini|')",5000),g.evaluate("S.sentSig"))
    ok('   as a file of its own',sh("$f=[Windows.Forms.Clipboard]::GetFileDropList(); (Get-Item $f[0]).Name+' '+$f.Count+' '+($f[0] -like '*neiner-remote-paste*')")=='win.ini 1 True'); print('   after:',g.evaluate("__cl.join(' | ')")); sh("Set-Clipboard 'x'"); g.wait_for_timeout(900)
    g.evaluate("disconnect()"); g.wait_for_timeout(500)
    chart.kill(); done()
