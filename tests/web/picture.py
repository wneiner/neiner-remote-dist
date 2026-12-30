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
 window.onHost=(l,m)=>{ if(l==='ctl'&&typeof m==='string'){const c=JSON.parse(m);if(c.cmd==='keyframe'){keyReq++;want=true}if(c.cmd==='lost')window.saidLost=c.ts} };
 clearInterval(window.__vt); const one=()=>{ if(vs?.readyState!=='open'||vopt.mute)return; let f=F[i]; if(want){ for(let k=0;k<F.length;k++){const j=(i+k)%F.length;if(F[j][0]){i=j;break}} f=F[i];want=false }
   let au=raw.slice(f[1],f[1]+f[2]); if(Math.random()<vopt.corrupt)for(let k=0;k<40;k++)au[Math.floor(Math.random()*au.length)]=Math.random()*255; const msgs=[]; const Z=vopt.spare?300:60000,n=Math.max(1,Math.ceil(au.length/Z)),m=vopt.spare?Math.max(1,Math.ceil(n/4)):0;
   for(let k=0;k<n;k++){const p=au.subarray(k*Z,(k+1)*Z),b=new Uint8Array(16+p.length),v=new DataView(b.buffer);b[0]=1;b[1]=f[0];v.setUint16(2,k,true);v.setUint16(4,n,true);v.setUint32(8,seq,true);v.setUint32(12,seq*33333,true);b.set(p,16);if(m){b[1]|=2;v.setUint16(6,m,true)}msgs.push(b)}
   for(let j=0;j<m;j++){const b=new Uint8Array(16+2+Z),v=new DataView(b.buffer);b.set(msgs[0].subarray(0,16));v.setUint16(2,n+j,true);let len=0;for(let k=j;k<n;k+=m){const p=au.subarray(k*Z,(k+1)*Z);len^=p.length;for(let q=0;q<p.length;q++)b[18+q]^=p[q]}v.setUint16(16,len,true);msgs.push(b)}
   if(vopt.wait){(window.late=window.late||[]).push(...msgs);seq++;vsent++;i=(i+1)%F.length;if(late.length>=vopt.wait){for(const b of late)vs.send(b);late=[]}return}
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
    v=g.evaluate("""async()=>{ const c=document.createElement('canvas');c.width=c.height=128;c.getContext('2d').fillRect(0,0,128,128); const png=new Uint8Array(await (await new Promise(r=>c.toBlob(r))).arrayBuffer());
      const keep={...Sharp}, tile=(g,i)=>{const b=new Uint8Array(6+png.length),d=new DataView(b.buffer);d.setUint32(0,g,true);d.setUint16(4,i,true);b.set(png,6);return sharpTile(b.buffer)}, quick=(g,...i)=>{const d=new DataView(new ArrayBuffer(5+2*i.length));d.setUint8(0,0x82);d.setUint32(1,g,true);i.forEach((x,k)=>d.setUint16(5+2*k,x,true));onHostInput(d.buffer)}, has=()=>[...Sharp.have].sort().join();
      const out=[]; sharpReset({w:640,h:384,size:128,g:10}); await tile(10,0); await tile(10,1); await tile(10,2); out.push(has()); quick(11,1); out.push(has()); await tile(10,1); out.push(has()); await tile(11,1); out.push(has()); quick(11,1); sharpStale({g:11,i:[1]}); out.push(has()); quick(12,0,1); quick(12,0,1); out.push(has()); quick(9,2); out.push(has()); sharpClear(); return out }""")
    ok('a changed part goes at once, late and repeated words about it do no harm',v==['0,1,2','0,2','0,2','0,1,2','0,1,2','2','2'],v)
    g.evaluate("vopt.wait=9"); g.wait_for_timeout(1500); a=g.evaluate("[keyReq,WC.stat.dropped,WC.expect]"); g.wait_for_timeout(6000); b=g.evaluate("[keyReq,WC.stat.dropped,WC.expect]"); ok('a line that stops and then brings nine frames at once: none is thrown away, no new picture asked for',a[:2]==b[:2] and b[2]-a[2]>120,(a,b)); g.evaluate("vopt.wait=0"); g.wait_for_timeout(500)
    v=g.evaluate("()=>{const e={count:3,spare:2,got:2,late:0,bytes:3,parts:[Uint8Array.of(97,98,99),undefined,undefined,Uint8Array.of(2,0,97^102,98,99),Uint8Array.of(2,0,100,101)]};e.got=1;wcMend(e,0);wcMend(e,1);return [...e.parts.slice(0,3).map(p=>String.fromCharCode(...p)),e.got,e.bytes,e.late]}"); ok('missing parts come out of the spare ones, the way the PC makes them',v==['abc','de','f',3,6,2],v)
    g.evaluate("window.saidLost=0;vopt.spare=1;vopt.loss=.01"); g.wait_for_timeout(1000); r=rate(8); ok('with spare parts 1% loss is hardly seen',r[0]>.75 and r[1]<=8,r); ok('   and the PC hears how much gets lost',3<(g.evaluate("window.saidLost")or 0)<40,g.evaluate("window.saidLost")); g.evaluate("vopt.shuffle=1"); r=rate(); ok('   also in the wrong order',r[0]>.7,r); g.evaluate("vopt.shuffle=0;vopt.loss=0;vopt.spare=0"); g.wait_for_timeout(800)
    s4="()=>{const M=(w,h)=>{S.info.monitors=[{i:0,w,h}];S.info.monitors[0].i=HostPref.get(S.host.id).monitor??0;const a=streamSettings();return a.maxw+'x'+a.maxh};const o=S.info.monitors,r=[M(3840,2160),M(1920,1080),M(2160,3840)];S.thin=true;r.push(M(3840,2160));S.thin=false;Prefs.set('res',NATIVE);r.push(M(3840,2160));Prefs.set('res',0);Prefs.set('fit','none');r.push(M(3840,2160));Prefs.set('fit','contain');S.info.monitors=o;return r}"
    v=g.evaluate(s4); ok('a 4K screen in a small window comes as 1080p; Native and Actual size stay whole',v==['1920x1080','0x0','1080x1920','1920x1080','0x0','0x0'],v)
    g.evaluate("vopt.shuffle=1"); r=rate(); ok('parts in the wrong order are put together',r[0]>.9,r); g.evaluate("vopt.shuffle=0")
    g.evaluate("onInfo(Object.assign(INFO(),{outw:1280,outh:720}))"); g.wait_for_timeout(1200); r=rate(3); ok('a change of size restarts the picture',r[0]>.8,r)
    conn="log.filter(x=>x==='connect').length"; c0=g.evaluate(conn)
    g.evaluate("vopt.pairs=1"); g.wait_for_timeout(7000); ok('frames that arrive two at a time are no reason to change the player',not g.evaluate("S.forceTrack") and g.evaluate(conn)==c0,g.evaluate("[S.forceTrack,WC.stat]")); g.evaluate("vopt.pairs=0")
    g.evaluate("()=>{window.__raf=requestAnimationFrame;window.__q=[];window.requestAnimationFrame=(f)=>{__q.push(f);return 1}}"); g.wait_for_timeout(8000); g.evaluate("()=>{window.requestAnimationFrame=__raf;__q.forEach(f=>f(performance.now()))}") # what a browser does with a tab nobody looks at
    ok('another tab in front for a while: still connected, same player',not g.evaluate("S.forceTrack") and g.evaluate(conn)==c0,g.evaluate("[S.forceTrack,WC.stat]")); r=rate(3); ok('   and the picture goes on at once',r[0]>.8,r)
    h=page(p); login(h); h.evaluate("window.vopt0={mute:1}"); start(h); h.wait_for_timeout(8000); ok('a PC that can\'t read its screen for a while: no new connection',h.evaluate("S.connected&&!S.forceTrack&&"+conn+"===1"),h.evaluate("[S.connected,S.forceTrack,"+conn+"]")); h.evaluate("vopt.mute=0"); ok('   and the picture comes when it can',until(h,painted+">10",6000)); ok('   no script errors',not errs(h),errs(h))
    h.evaluate("Object.defineProperty(WC.dec,'decodeQueueSize',{get:()=>99})"); ok('a device that really can\'t keep up gets the other player',until(h,"S.forceTrack",15000)); h.context.close()
    n=g.evaluate("log.length"); g.evaluate("vopt.corrupt=1"); g.wait_for_timeout(9000); print('   broken data: compatible player',g.evaluate("S.forceTrack"),'connects',g.evaluate("log.filter(x=>x==='connect').length")); ok('broken data doesn\'t end in a loop',g.evaluate("log.filter(x=>x==='connect').length")<=3); 
    # a whole picture of a big screen that takes long: nobody asks for a second one, and what follows it is kept
    r=g.evaluate("""async()=>{const keep={...WC,pend:WC.pend,ready:WC.ready}, asked=[], c0=S.ctl.send, dec=WC.dec; S.ctl.send=function(m){if(String(m).includes('"keyframe"'))asked.push(1);else c0.call(this,m)};
      const part=(seq,key,i,n)=>{const b=new Uint8Array(20),d=new DataView(b.buffer);b[0]=1;b[1]=key?1:0;d.setUint16(2,i,true);d.setUint16(4,n,true);d.setUint32(8,seq,true);d.setUint32(12,seq*1000,true);wcOnChunk(b.buffer)};
      const got=[];WC.dec={decodeQueueSize:0,state:'configured',decode:x=>got.push(x.type+x.timestamp),close(){},flush:async()=>{}};
      WC.pend.clear();WC.ready.clear();WC.haveKey=false;WC.lastKeyReq=0;const B=5e6;
      part(B,true,0,3);part(B+1,false,0,1);await sleep(300);part(B+2,false,0,1);part(B,true,1,3);await sleep(300);part(B+3,false,0,1);const early=asked.length;
      part(B,true,2,3);const out=[early,got.length,WC.expect-B,WC.haveKey];
      part(B+6,true,0,2);part(B+5,false,0,1);await sleep(1500);out.push(asked.length,WC.pend.has(B+6)); // a break, while the next whole picture is coming... and then stops coming
      part(B+9,false,0,1);await sleep(50);out.push(asked.length>0);
      S.ctl.send=c0;WC.dec=dec;wcReset();return out}""")
    ok('a whole picture on its way: no second one is asked for',r[0]==0 and r[1]==4 and r[2]==4 and r[3],r); ok('   one that stops half way is asked for again',r[6],r)
    ok('no script errors',not errs(g),errs(g)); mem=g.evaluate("performance.memory.usedJSHeapSize/1e6"); print('   heap',round(mem),'MB'); done()
