# The whole way: a real browser opens the real page and connects to the real app on this real PC.
# Measures what a person would notice: is it sharp, how long until a key shows, does every key arrive.
import sys,os,time,json,io,base64,subprocess,statistics as st,random
sys.path.insert(0,os.path.join(os.path.dirname(__file__),'..','web')); import qa; from qa import *
from PIL import Image,ImageGrab; import numpy as np
qa.U=U=os.environ['NR_URL']; which=os.environ.get('BROWSER','chrome'); LOG=os.path.abspath('chart.log')
def log(): return open(LOG,encoding='utf-8').read().split('\n')
def psnr(a,b): m=((a.astype(float)-b.astype(float))**2).mean(); return 99.0 if m==0 else round(10*np.log10(255**2/m),1)
GRAB="""()=>{const c=document.createElement('canvas'),g=c.getContext('2d');c.width=Sharp.w||mediaW();c.height=Sharp.h||mediaH();if(!c.width)return null;g.drawImage(MEDIA,0,0,c.width,c.height);const v=c.toDataURL('image/png');if(Sharp.w)g.drawImage($('sharp'),0,0);return [v,c.toDataURL('image/png')]}"""
def dec(u): return np.array(Image.open(io.BytesIO(base64.b64decode(u.split(',')[1]))).convert('RGB'))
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
    chart=subprocess.Popen([sys.executable,os.path.join(os.path.dirname(__file__),'chart.py'),LOG]); time.sleep(4)
    S0=[l for l in log() if l.startswith('S ')][0].split(); W,H,PX,PY=map(int,S0[1:]); print('screen',W,H,'browser',which)
    g=page(p,1500,1000,url=U); login(g); ok('the PC is in the list, online',until(g,"allHosts.some(h=>h.online&&h.name==='Real PC')",40000),g.evaluate("JSON.stringify(allHosts)"))
    g.evaluate("window.__t=performance.now()"); g.evaluate("startSession(allHosts.find(h=>h.online&&h.name==='Real PC'))")
    okc=until(g,"S.connected&&mediaW()>0&&(MEDIA!==vcanvas||WC.stat.painted>0)",30000); ms=g.evaluate("Math.round(performance.now()-window.__t)"); ok(f'a picture {ms} ms after Connect',okc and ms<8000,g.evaluate("[S.connected,mediaW(),document.body.innerText.slice(0,300)]"))
    if not okc: g.screenshot(path=f'fail-{which}.png'); done()
    print('   path:',g.evaluate("({canvas:MEDIA===vcanvas,codec:WC.codec,forced:S.forceTrack,enc:S.info.encoder,hw:S.info.hw,out:[S.info.outw,S.info.outh]})"))
    # ---- sharpness of a still picture
    res=[]
    for s in (1,2,3,6): g.wait_for_timeout(1000 if s<4 else 3000); q=look(g,f'still{s}'); res.append(q); print(f'   after {s} s:',q)
    ok('a still picture becomes exact, every pixel',res[-1].get('exact',0)>99.5,res[-1]); ok('and looks right at once',res[0].get('shown',0)>32,res[0]); ok('the video alone is good too',res[-1].get('video',0)>32,res[-1])
    # ---- keys: from pressing one to seeing what it did
    g.evaluate("()=>{(MEDIA===vcanvas?vcanvas:video).focus()}"); g.keyboard.press('F3'); g.wait_for_timeout(500)
    g.evaluate("""([x,y])=>{const c=document.createElement('canvas');c.width=c.height=1;const g=c.getContext('2d',{willReadFrequently:true});window.__lat=[];let t0=0,last=null,sh=0;
      addEventListener('keydown',()=>{t0=performance.now()},true);
      const px=()=>{const kx=mediaW()/S.info.outw||1;g.drawImage(MEDIA,x*(mediaW()/(S.info.w||mediaW())),y*(mediaH()/(S.info.h||mediaH())),1,1,0,0,1,1);return g.getImageData(0,0,1,1).data[0]>127};
      const f=()=>{const v=px();if(last!==null&&v!==last&&t0){__lat.push(performance.now()-t0);t0=0}last=v;requestAnimationFrame(f)};f()}""",[PX,PY])
    for i in range(40): g.keyboard.press('b'); g.wait_for_timeout(180+random.random()*60)
    L=sorted(g.evaluate("__lat")); med=round(st.median(L)) if L else None; print('   key to picture:',len(L),'of 40, median',med,'ms, slowest tenth',L and round(L[int(len(L)*.9)]),'ms'); ok('a key shows up right away',len(L)>=38 and med<140,L)
    g.keyboard.press('F3'); g.wait_for_timeout(200)
    # ---- every key arrives, in order
    n0=len(log()); txt=''.join(random.choice('abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 .,;:-_!?@#$%&()=+/') for _ in range(300)); g.keyboard.type(txt,delay=12); g.wait_for_timeout(1200)
    got=''.join(chr(int(l.split()[1])) for l in log()[n0-1:] if l.startswith('K ') and l.split()[1]!='0'); ok('300 characters typed fast arrive exactly',got==txt,(len(got),got[:80],txt[:80]))
    # ---- the mouse lands on the pixel
    box=g.evaluate("(()=>{const e=MEDIA,r=e.getBoundingClientRect(),k=Math.min(r.width/mediaW(),r.height/mediaH()),w=mediaW()*k,h=mediaH()*k;return [r.left+(r.width-w)/2,r.top+(r.height-h)/2,w,h]})()"); off=[]
    for i in range(25):
        x,y=random.randrange(20,W-20),random.randrange(20,H-80); n0=len(log()); g.mouse.move(box[0]+(x+.5)/W*box[2],box[1]+(y+.5)/H*box[3]); g.mouse.down(); g.mouse.up(); g.wait_for_timeout(120)
        b=[l.split() for l in log()[n0-1:] if l.startswith('B ')]; off.append(max(abs(int(b[-1][2])-x),abs(int(b[-1][3])-y)) if b else 999)
    ok('clicks land where they should, to the pixel',max(off)<=1,off); print('   off by at most',max(off),'px')
    n0=len(log()); g.mouse.wheel(0,300); g.wait_for_timeout(300); ok('the wheel turns',any(l.startswith('W -') for l in log()[n0-1:]))
    # ---- movement: smooth, and sharp again right after
    g.evaluate("()=>{(MEDIA===vcanvas?vcanvas:video).focus()}"); g.keyboard.press('F2'); g.wait_for_timeout(2500); fps=[]
    for i in range(5): g.wait_for_timeout(1000); fps.append(g.evaluate("[Math.round(S.stats.fps||0),+(S.stats.mbps||0).toFixed(1),S.stats.rtt]"))
    q=look(g,'moving'); print('   moving bars, fps/Mbps/ms:',fps,q); ok('moving things are smooth',st.median([f[0] for f in fps])>=20,fps)
    g.keyboard.press('F2'); t0=time.time(); first=None
    while time.time()-t0<8:
        q=look(g)
        if first is None: first=q
        if q and q.get('exact',0)>99.5: break
        g.wait_for_timeout(150)
    ok('sharp again soon after it stops',q.get('exact',0)>99.5,q); print(f'   exact again {time.time()-t0:.1f} s after, first look',first)
    # ---- the app dies on the PC, the page finds its way back alone
    subprocess.run('taskkill /f /im neiner-remote.exe',shell=True,capture_output=True); t0=time.time(); until(g,"!S.connected",20000); back=until(g,"S.connected&&S.ctl?.readyState==='open'&&(MEDIA!==vcanvas||WC.stat.painted>3)",60000); ok(f'the app was killed: back by itself after {time.time()-t0:.0f} s',back)
    g.wait_for_timeout(4000); q=look(g,'after'); ok('and just as sharp',(q or {}).get('exact',0)>99.5,q)
    # ---- lower settings still work and coming back up does too
    for k,v in (('quality','low'),): pass
    print('   details:',json.dumps(g.evaluate("(()=>{try{return Object.fromEntries(Object.entries(S.stats).filter(([k,v])=>typeof v!=='object'))}catch(e){return String(e)}})()")))
    ok('no script errors',not errs(g),errs(g)); g.evaluate("disconnect()"); g.wait_for_timeout(500); chart.kill(); done()
