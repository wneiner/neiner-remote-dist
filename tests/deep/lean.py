# What the real Windows app and the page use while nothing happens, and while something does.
import sys,os,time,json,subprocess,psutil
sys.path.insert(0,os.path.join(os.path.dirname(__file__),'..','web')); import qa; from qa import *
qa.U=U=os.environ['NR_URL']; SECS=int(os.environ.get('SECS','40')); MAX=json.loads(os.environ.get('MAX','{}'))
def snap():
    o={}
    for x in psutil.process_iter(['name']):
        try:
            n=(x.info['name'] or '').lower()
            if not (n.startswith('neiner-remote') or n in ('dwm.exe','audiodg.exe','lsass.exe','csrss.exe','svchost.exe')): continue
            c=x.cpu_times(); i=x.io_counters(); s=x.num_ctx_switches(); m=x.memory_full_info() if n.startswith('neiner') else None
            o[x.pid]=(n+' '+' '.join(x.cmdline()[1:3]) if n.startswith('neiner') else n,c.user+c.system,s.voluntary+s.involuntary,i.write_bytes,i.read_bytes,(m.private/1048576,m.rss/1048576,x.num_threads(),x.num_handles()) if m else None)
        except Exception: pass
    return o
with sync_playwright() as p:
    def run(name,g=None,c=None):
        M=lambda:{x['name']:x['value'] for x in c.send('Performance.getMetrics')['metrics']} if c else {}
        req=[]; f=lambda r:req.append(r.url)
        if g: g.on('request',f)
        m=M(); a=snap(); t=time.time(); (g.wait_for_timeout(SECS*1000) if g else time.sleep(SECS)); b=snap(); dt=time.time()-t; n=M(); tot=0
        for q,v in b.items():
            w=a.get(q); d=(v[1]-w[1])/dt*100 if w else 0; nr=v[0].startswith('neiner')
            if nr: tot+=d
            if nr or d>.3: print(f"   {v[0][:40]:40} {d:6.3f}% of a core, {(v[2]-(w[2] if w else 0))/dt:7.1f} switches/s, {(v[3]-(w[3] if w else 0))/1024:6.0f} KB written"+(f", {v[5][0]:.0f} MB own, {v[5][1]:.0f} MB in use, {v[5][2]} threads, {v[5][3]} handles" if v[5] else ''))
        print(f"== {name}: the app {tot:.3f}% of a core"+(f" | page busy {(n['TaskDuration']-m['TaskDuration'])/dt*100:.2f}%, script {(n['ScriptDuration']-m['ScriptDuration'])/dt*100:.2f}%, styles {(n['RecalcStyleCount']-m['RecalcStyleCount'])/dt:.1f}/s, {len(req)*60/dt:.1f} requests/min, heap {n['JSHeapUsedSize']/1e6:.0f} MB" if c else ''),flush=True)
        if name in MAX: ok(f'{name}: not more than {MAX[name]}%',tot<=MAX[name],tot)
        if g: g.remove_listener('request',f)
    time.sleep(45); run('nobody there')
    g=page(p,1200,860,url=U); login(g); c=g.context.new_cdp_session(g); c.send('Performance.enable'); H="allHosts.find(h=>h.online&&h.name==='Real PC')"; ok('the PC is there',until(g,'!!'+H,40000)); g.wait_for_timeout(4000); run('dashboard',g,c)
    g.evaluate(f"startSession({H})"); ok('connected',until(g,"S.connected&&!!S.info&&(WC.stat.painted>0||video.videoWidth>0)",30000)); g.wait_for_timeout(8000); run('session, still picture',g,c)
    ch=subprocess.Popen([sys.executable,'tests/deep/chart.py','rate.log','move']); g.wait_for_timeout(6000); print('   ',g.evaluate("[S.hstats?.fps,S.hstats?.kbps,S.vstream?'fast':'compatible',S.info.w,S.info.h]")); run('session, moving',g,c); ch.kill(); g.wait_for_timeout(4000)
    g.evaluate("disconnect()"); g.context.close(); time.sleep(20); run('after the session')
done()
