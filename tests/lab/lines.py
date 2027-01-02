# The real app and a real browser over all kinds of lines, from good to awful: what arrives, what stands still, and how it comes
# back when the line dies. NR_BIN is what build.sh made. The server is ../web/srv.mjs. BROWSER=firefox for the other one.
import sys,os,subprocess,time,json,tempfile,statistics; sys.path.insert(0,os.path.join(os.path.dirname(os.path.abspath(__file__)),'../web'))
from qa import *
import urllib.request as u
BIN=os.environ['NR_BIN']; LOG='/tmp/lab_rate.log'; DEAD='/tmp/lab_dead'
#      name                                             line                    screen      least fps, most % standing still, least kbit/s the speed control may end at
LINES=[('a good one','5,0,100000,3000,1',(1920,1080),18,5,8000),
       ('a relay far away: 144 ms, 1% lost','72,0.01,20000,400,0',(1920,1080),18,12,5000),
       ('a small screen over it','72,0.01,20000,400,0',(1024,768),30,8,5000),
       ('5 Mbit/s, 3% lost, uneven','40,0.03,5000,120,8',(1920,1080),16,15,950),
       ('2 Mbit/s, 3% lost','40,0.03,2000,120,8',(1920,1080),13,25,450),
       ('1.5 Mbit/s','40,0,1500,200,5',(1920,1080),13,25,450),
       ('a router that holds everything back for seconds','20,0,4000,3000,2',(1920,1080),16,10,1500)]
for f in (DEAD,'/tmp/lab_mode'):
    if os.path.exists(f): os.remove(f)
seed.seed()
with sync_playwright() as p:
    g=page(p,1200,860); login(g)
    r=g.evaluate("async()=>api('/api/installer/link',{name:'lab'})"); code=r['linux'].split('/l/')[1].split(' ')[0]; ident='0f0f0f0f-aaaa-bbbb-cccc-'+os.urandom(6).hex()
    k=json.load(u.urlopen(u.Request('http://localhost:8790/api/enroll',json.dumps(dict(code=code,id=ident)).encode(),{'content-type':'application/json'}))); D=tempfile.mkdtemp(prefix='nr-'); H=f"allHosts.find(h=>h.id==='{ident}')"
    json.dump(dict(server='http://localhost:8791',key=k['key'],name=k['name'],id=ident,user='tester'),open(D+'/config.json','w')); proc=None
    def app(line,scr):
        global proc
        if proc: g.evaluate("disconnect()"); proc.terminate(); proc.wait(10)
        L=open(D+'/out.log','a'); proc=subprocess.Popen([BIN,'agent'],env={**os.environ,'NR_DATA':D,'LAB':line,'LABW':str(scr[0]),'LABH':str(scr[1])},stdout=L,stderr=L); t0=time.time()
        until(g,f"(loadHosts(),{H}?.online&&{H}.last_seen!==window.seen0)",25000); g.evaluate(f"()=>{{window.seen0={H}.last_seen}}"); g.wait_for_timeout(1500); t=time.time(); g.evaluate(f"startSession({H})"); c=until(g,"S.connected&&(WC.stat.painted>0||!S.vstream&&video.videoWidth>0)",25000); g.evaluate("closeAllDialogs()"); return c,time.time()-t
    g.evaluate("()=>{window.seenAt=[];let l=-1;const f=()=>{if(S.vstream&&WC.stat.painted!==l){l=WC.stat.painted;seenAt.push(performance.now())}requestAnimationFrame(f)};f();window.seenN=0;const v=()=>{seenAt.push(performance.now());seenN++;video.requestVideoFrameCallback(v)};video.requestVideoFrameCallback?.(v)}")
    only=os.environ.get('ONLY')
    for name,line,scr,fps,still,least in LINES:
        if only and only not in name: continue
        c,t=app(line,scr); g.wait_for_timeout(4000); g.evaluate("seenAt=[]"); a=[]
        for i in range(12): g.wait_for_timeout(1000); a.append(g.evaluate("[S.hstats?.fps||0,S.hstats?.kbps||0,S.hstats?.target||0]"))
        at=g.evaluate("seenAt"); gaps=[y-x for x,y in zip(at,at[1:])]; seen=len(at)/12; stood=sum(x for x in gaps if x>150)/120+max(0,(12-(at[-1]-at[0])/1000) if len(at)>1 else 12)*8
        L=open(LOG).read().split('\n') if os.path.exists(LOG) else []; keys=sum(' KEY ' in l for l in L); aim=a[-1][2]
        print(f"   {name}: there after {t:.1f} s; {seen:.0f} of {statistics.mean(x[0] for x in a):.0f} pictures a second, stood still {stood:.0f}%, longest {max(gaps or [0]):.0f} ms; {statistics.mean(x[1] for x in a):.0f} kbit/s, aim {aim:.0f}; {keys} whole pictures, {g.evaluate('S.forceTrack')} {g.evaluate('Log.cur?.mends||0')}")
        ok(name+': the picture moves',c and seen>=fps and stood<=still,(seen,fps,stood,still)); ok('   the speed control finds what the line can do',aim>=least,(aim,least)); ok('   no storm of whole pictures',keys<=5,keys)
    if not only or only=='dead':
        VID=bool(os.environ.get('VIDEO')); VID and g.evaluate("()=>{Prefs.set('decoder','video')}") # the picture as a video, which is what Firefox on a phone gets
        app('40,0.01,20000,400,3',(1024,768)); g.wait_for_timeout(3000); g.evaluate("()=>{window.pc0=S.pc}")
        g.evaluate('''()=>{window.sigs=[];const n=(...a)=>sigs.push([new Date().toISOString().slice(14,23),...a]),o=takeOffer,i=signal,c=onPcState;
          takeOffer=(s)=>{n('offer in',String(offerNo(s)),S.pc?.connectionState,String(S.pc?.offerNo));const r=o(s);r.then(()=>n('taken'),(e)=>n('not taken',e));return r};
          signal=(a,m)=>{n('out',m.type,m.no||'');return i(a,m)}; onPcState=(s)=>{n('state',s);return c(s)};
          S.pc.addEventListener('iceconnectionstatechange',()=>n('ice',S.pc?.iceConnectionState))}''')
        if os.environ.get('CHAOS')=='lost': # every first answer vanishes on its way: the PC asks again, the page says it again
            seen=set()
            def lose(r):
                d=json.loads(r.request.post_data or '{}').get('data') or {}
                if d.get('type')=='answer' and d.get('no') and d['no'] not in seen: seen.add(d['no']); print('   (an answer lost)'); return r.fulfill(json={'ok':True})
                r.continue_()
            g.route('**/api/client/send',lose)
        elif os.environ.get('CHAOS'): # the server is unwell at the same time: every third question gets no answer, or a wrong one
            import random; g.route('**/api/client/*',lambda r: r.abort() if random.random()<.2 else r.fulfill(status=502,body='<html>bad gateway') if random.random()<.15 else r.continue_())
        for d in [float(x) for x in os.environ.get('DEADS','0.7 1.5 3 6 12').split()]:
            g.evaluate('sigs.push([new Date().toISOString().slice(14,23),"== dead"])'); open(DEAD,'w').close(); time.sleep(d); g.evaluate('sigs.push([new Date().toISOString().slice(14,23),"== alive"])'); PN="seenN" if VID else "WC.stat.painted"; n=g.evaluate(f"[S.gen,{PN}]"); os.remove(DEAD); t=time.time(); b=until(g,f"S.connected&&{PN}>({str(VID).lower()}||S.gen==={n[0]}?{n[1]}:0)+3",25000); t=time.time()-t; same=g.evaluate("S.pc===pc0"); g.evaluate("()=>{pc0=S.pc}")
            print(f'   dead for {d} s: back {t:.1f} s after it lives again, same session: {same}'); same and t<4 or print('      why:',g.evaluate('JSON.stringify(Object.values(Log.all()).sort((a,b)=>b.start-a.start).slice(0,2).map(x=>x.ev))')[:1500],'\n'+open(D+'/agent.log').read()[-5000:],g.evaluate('sigs.map(x=>x.join(" ")).join("\\n")')); ok(f'nothing gets through for {d} s: back soon, in the same session',b and t<(16 if os.environ.get('CHAOS')=="lost" else 6) and same,(t,same)); g.wait_for_timeout(8000)
            if not(b and t<4 and same): print('\n'.join(l for l in open(D+'/out.log',errors='replace').read().split('\n')[-60:]))
    # a phone that goes on over another way while the old one falls silent: the PC goes along instead of hanging up
    if not only or only=='two':
        os.environ['LABTWO']='1'; app('8,0,50000,800,1',(1024,768)); g.wait_for_timeout(3000); g.evaluate("()=>{window.pc0=S.pc}")
        g.evaluate('''()=>{window.sigs=[];const n=(...a)=>sigs.push([new Date().toISOString().slice(14,23),...a]),o=takeOffer,i=signal,c=onPcState;
          takeOffer=(s)=>{n('offer in',String(offerNo(s)),S.pc?.connectionState,String(S.pc?.offerNo));const r=o(s);r.then(()=>n('taken'),(e)=>n('not taken',e));return r};
          signal=(a,m)=>{n('out',m.type,m.no||'');return i(a,m)}; onPcState=(s)=>{n('state',s);return c(s)};
          S.pc.addEventListener('iceconnectionstatechange',()=>n('ice',S.pc?.iceConnectionState))}'''); g.evaluate('sigs.push([new Date().toISOString().slice(14,23),"== two"])'); open('/tmp/lab_two','w').close(); g.wait_for_timeout(15000); n=g.evaluate("WC.stat.painted"); g.wait_for_timeout(27000); m=g.evaluate("WC.stat.painted")
        g.evaluate("S.pc===pc0&&S.connected") or print('\n'.join(g.evaluate('sigs.map(x=>x.join(" "))')),'\n',open(D+'/agent.log').read()[-4000:])
        ok('another way than the PC picked: nobody hangs up',g.evaluate("S.pc===pc0&&S.connected") and m-n>300,(m-n,g.evaluate("(Log.cur?.ev||[]).map(e=>e.m)"))); del os.environ['LABTWO']; os.remove('/tmp/lab_two')
    # the other way the picture can come: as a video, which is what Firefox on a phone gets
    if (not only or only=='video') and BROWSER!='firefox': # the one for tests has no H.264 there
        g.evaluate("()=>{Prefs.set('decoder','video')}")
        for name,line,scr,fps,still in (('as a video, a good line','5,0,100000,3000,1',(1920,1080),18,5),('as a video, far away, 1% lost','72,0.01,20000,400,0',(1024,768),20,15),('as a video, 5 Mbit/s, 3% lost, uneven','40,0.03,5000,120,8',(1024,768),12,30),('as a video, a router that holds everything back','20,0,3000,3000,2',(1920,1080),8,55)):
            c,t=app(line,scr); g.wait_for_timeout(6000); g.evaluate("seenAt=[]"); a=[]
            for i in range(12): g.wait_for_timeout(1000); a.append(g.evaluate("[S.hstats?.fps||0,S.hstats?.kbps||0,S.hstats?.target||0]"))
            at=g.evaluate("seenAt"); gaps=[y-x for x,y in zip(at,at[1:])]; stood=sum(x for x in gaps if x>150)/120
            print(f"   {name}: there after {t:.1f} s; {len(at)/12:.0f} of {statistics.mean(x[0] for x in a):.0f} a second, stood still {stood:.0f}%, longest {max(gaps or [0]):.0f} ms; {statistics.mean(x[1] for x in a):.0f} kbit/s, aim {a[-1][2]:.0f}, video {not g.evaluate('!!S.vstream')}, rtt {g.evaluate('Math.round(S.stats.rtt||0)')}, buffer {g.evaluate('Math.round(S.stats.jb||0)')} ms")
            ok(name,c and len(at)/12>=fps and stood<=still and not g.evaluate('!!S.vstream'),(len(at)/12,stood,g.evaluate('!!S.vstream')))
    if not only or only=='files': # a download while the line goes silent: it goes on by itself, and is whole
        import hashlib
        app('20,0.002,40000,900,2',(1024,768)); g.evaluate("disconnect()"); g.wait_for_timeout(1500); W=tempfile.mkdtemp(prefix='nr-'); big=os.urandom(60<<20); os.chmod(W,0o755); open(W+'/big.bin','wb').write(big); os.chmod(W+'/big.bin',0o644); g.evaluate('window.showSaveFilePicker=undefined')
        g.evaluate(f"Drive.open({H})"); until(g,"Drive.link?.up",20000); g.evaluate("p=>Drive.go(p)",W); until(g,"Drive.shown.length>0",15000)
        for d in [float(x) for x in os.environ.get('QUIET','3 8').split()]:
            with g.expect_download(timeout=90000) as dl:
                g.evaluate("()=>{DX.all=[];Drive.get([Drive.shown.find(e=>e.n==='big.bin')])}"); until(g,"DX.all.at(-1)?.got>4e6",20000); open(DEAD,'w').close(); time.sleep(d/2); m=g.evaluate('DX.all.at(-1).got'); time.sleep(d/2); n=g.evaluate("DX.all.at(-1).got"); ok('   the line really was dead',d<5 or n-m<3e5,(m,n)); os.remove(DEAD); t=time.time(); b=until(g,f"DX.all.at(-1).got>{n}+2e6",40000); t=time.time()-t; print('   after',g.evaluate('JSON.stringify([Math.round(performance.now()),DX.all.map(t=>[t.st,t.got,t.err||""]),Drive.link.up,Drive.link.pc?.connectionState])'))
            whole=hashlib.sha256(open(dl.value.path(),'rb').read()).digest()==hashlib.sha256(big).digest(); print(f'   files, dead for {d} s: goes on {t:.1f} s after it lives again, whole: {whole}'); t<6 or print('      '+g.evaluate("Drive.link.hist.slice(-16).join('\\n      ')+'\\n      now '+Math.round(performance.now())+' '+JSON.stringify(DX.all.map(t=>[t.st,t.got,t.size]))"),'\n',open(D+'/agent.log').read()[-2500:]); ok(f'a download goes on after {d} s of silence, and is whole',b and t<13 and whole,(t,whole))
            g.wait_for_timeout(4000)
    ok('no script errors',not errs(g),errs(g)); proc.terminate(); proc.wait(10); L=open(D+'/out.log').read(); ok('no crash','panic' not in L and 'fatal error' not in L,L[-1500:])
done()
