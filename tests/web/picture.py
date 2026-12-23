# The fast picture path: real H.264 with loss, junk and broken data.
# the fast picture path in a real browser: real H.264 over a data channel, with loss, junk and broken data
from qa import *
import subprocess,base64
seed.seed()
P=json.loads(subprocess.check_output('ffprobe -v error -show_packets -of json /tmp/nr-test.h264',shell=True))['packets']; d=open('/tmp/nr-test.h264','rb').read()
F=[(1 if 'K' in x['flags'] else 0,int(x['pos']),int(x['size'])) for x in P][:300]
STREAM=r"""()=>{ const inner=window.api; // adds a video channel the way the PC does
 window.vs=null; window.vopt=Object.assign({loss:0,junk:0,corrupt:0,dup:0,shuffle:0,pairs:0,mute:0},window.vopt0); let odd=0; window.keyReq=0; window.vsent=0;
 const raw=Uint8Array.from(atob(window.__d),c=>c.charCodeAt(0)); const F=window.__f; let i=0,seq=0,want=true;
 const add=()=>{ const o=hpc.createOffer.bind(hpc); if(window.lastOpts?.vmode!=='wc')return; const c=hpc.createDataChannel('vstream',{ordered:false,maxPacketLifeTime:300}); c.binaryType='arraybuffer'; window.vs=c; };
 const mk=RTCPeerConnection; window.addVs=add;
 window.onHost=(l,m)=>{ if(l==='ctl'&&typeof m==='string'&&JSON.parse(m).cmd==='keyframe'){keyReq++;want=true} };
 clearInterval(window.__vt); const one=()=>{ if(vs?.readyState!=='open'||vopt.mute)return; let f=F[i]; if(want){ for(let k=0;k<F.length;k++){const j=(i+k)%F.length;if(F[j][0]){i=j;break}} f=F[i];want=false }
   let au=raw.slice(f[1],f[1]+f[2]); if(Math.random()<vopt.corrupt)for(let k=0;k<40;k++)au[Math.floor(Math.random()*au.length)]=Math.random()*255; const n=Math.max(1,Math.ceil(au.length/60000)); const msgs=[];
   for(let k=0;k<n;k++){const p=au.subarray(k*60000,(k+1)*60000),b=new Uint8Array(16+p.length),v=new DataView(b.buffer);b[0]=1;b[1]=f[0];v.setUint16(2,k,true);v.setUint16(4,n,true);v.setUint32(8,seq,true);v.setUint32(12,seq*33333,true);b.set(p,16);msgs.push(b)}
   seq++; vsent++; i=(i+1)%F.length; if(i===0)want=true; if(vopt.shuffle)msgs.reverse();
   for(const b of msgs){if(Math.random()<vopt.loss)continue;vs.send(b);if(vopt.dup)vs.send(b)}
   if(vopt.junk)for(const b of [new Uint8Array(0),new Uint8Array(15),new Uint8Array(16),Uint8Array.from([1,0,5,0,2,0,0,0,9,0,0,0,0,0,0,0]),Uint8Array.from([1,1,0,0,255,255,0,0,255,255,255,255,0,0,0,0]),Uint8Array.from([1,0,0,0,0,4,0,0,Math.random()*255,0,0,0,0,0,0,0,1]),Uint8Array.from([2,1,0,0,1,0,0,0,0,0,0,0,0,0,0,0])])if(b.length)vs.send(b);
 }; window.__vt=setInterval(()=>{ if(!vopt.pairs)return one(); odd^=1; if(odd){one();one()} },33); }"""
def start(g):
    g.evaluate("([d,f])=>{window.__d=d;window.__f=f}",[base64.b64encode(d).decode(),F])
    g.evaluate('('+HOST.replace("await offer();return{sid","window.lastOpts=b.opts;window.addVs?.();await offer();return{sid")+')()'); g.evaluate(STREAM)
    g.evaluate("startSession({id:'a1',name:'x'})"); return until(g,"S.connected",15000)
painted="WC.stat.painted"
with sync_playwright() as p:
    g=page(p); login(g); ok('session',start(g)); ok('fast picture starts',until(g,painted+">20",8000),g.evaluate("[S.forceTrack,WC.codec,keyReq,vsent]")); print('   codec',g.evaluate("WC.codec"),'size',g.evaluate("[vcanvas.width,vcanvas.height]"))
    def rate(s=4):
        a=g.evaluate("[WC.stat.painted,vsent,keyReq]"); g.wait_for_timeout(s*1000); b=g.evaluate("[WC.stat.painted,vsent,keyReq]"); return round((b[0]-a[0])/max(1,b[1]-a[1]),2),b[2]-a[2]
    r=rate(); ok('nearly every frame is shown',r[0]>.9 and r[1]<=1,r)
    g.evaluate("vopt.dup=1"); r=rate(); ok('frames sent twice do no harm',r[0]>.9,r); g.evaluate("vopt.dup=0;vopt.junk=1"); r=rate(); ok('junk between the frames does no harm',r[0]>.85 and not g.evaluate("S.forceTrack"),r); print('   incomplete frames held',g.evaluate("WC.pend.size"))
    g.evaluate("vopt.junk=0;vopt.loss=.03"); r=rate(6); ok('3% loss: keeps going, asks for new pictures',r[0]>.35 and not g.evaluate("S.forceTrack"),r); g.evaluate("vopt.loss=0"); g.wait_for_timeout(1500); r=rate(); ok('and is clean again right after',r[0]>.9,r)
    g.evaluate("vopt.shuffle=1"); r=rate(); ok('parts in the wrong order are put together',r[0]>.9,r); g.evaluate("vopt.shuffle=0")
    g.evaluate("onInfo(Object.assign(INFO(),{outw:1280,outh:720}))"); g.wait_for_timeout(1200); r=rate(3); ok('a change of size restarts the picture',r[0]>.8,r)
    conn="log.filter(x=>x==='connect').length"; c0=g.evaluate(conn)
    g.evaluate("vopt.pairs=1"); g.wait_for_timeout(7000); ok('frames that arrive two at a time are no reason to change the player',not g.evaluate("S.forceTrack") and g.evaluate(conn)==c0,g.evaluate("[S.forceTrack,WC.stat]")); g.evaluate("vopt.pairs=0")
    g.evaluate("()=>{window.__raf=requestAnimationFrame;window.__q=[];window.requestAnimationFrame=(f)=>{__q.push(f);return 1}}"); g.wait_for_timeout(8000); g.evaluate("()=>{window.requestAnimationFrame=__raf;__q.forEach(f=>f(performance.now()))}") # what a browser does with a tab nobody looks at
    ok('another tab in front for a while: still connected, same player',not g.evaluate("S.forceTrack") and g.evaluate(conn)==c0,g.evaluate("[S.forceTrack,WC.stat]")); r=rate(3); ok('   and the picture goes on at once',r[0]>.8,r)
    h=page(p); login(h); h.evaluate("window.vopt0={mute:1}"); start(h); h.wait_for_timeout(8000); ok('a PC that can\'t read its screen for a while: no new connection',h.evaluate("S.connected&&!S.forceTrack&&"+conn+"===1"),h.evaluate("[S.connected,S.forceTrack,"+conn+"]")); h.evaluate("vopt.mute=0"); ok('   and the picture comes when it can',until(h,painted+">10",6000)); ok('   no script errors',not errs(h),errs(h))
    h.evaluate("Object.defineProperty(WC.dec,'decodeQueueSize',{get:()=>99})"); ok('a device that really can\'t keep up gets the other player',until(h,"S.forceTrack",15000)); h.context.close()
    n=g.evaluate("log.length"); g.evaluate("vopt.corrupt=1"); g.wait_for_timeout(9000); print('   broken data: compatible player',g.evaluate("S.forceTrack"),'connects',g.evaluate("log.filter(x=>x==='connect').length")); ok('broken data doesn\'t end in a loop',g.evaluate("log.filter(x=>x==='connect').length")<=3); 
    ok('no script errors',not errs(g),errs(g)); mem=g.evaluate("performance.memory.usedJSHeapSize/1e6"); print('   heap',round(mem),'MB'); done()
