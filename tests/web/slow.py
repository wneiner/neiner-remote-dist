# A phone that is six times slower than this machine: is the picture still moved in every frame, and are the files usable?
from qa import *
seed.seed()
def frames(g,js):
    return g.evaluate("""async(js)=>{const fr=[];let rec=true,p=performance.now();const f=(t)=>{fr.push(performance.now()-p);p=performance.now();if(rec)requestAnimationFrame(f)};requestAnimationFrame(f);
      const long=[],o=new PerformanceObserver(l=>{for(const e of l.getEntries())long.push(e.duration)});o.observe({entryTypes:['longtask']});await (new Function('return (async()=>{'+js+'})()'))();rec=false;o.disconnect();fr.shift();fr.sort((a,b)=>a-b);
      return {n:fr.length,mid:fr[fr.length>>1],p95:fr[fr.length*.95|0],max:fr.at(-1),long:long.map(Math.round)}}""",js)
with sync_playwright() as p:
    g=page(p,412,860,touch=True); login(g); ok('connected',session(g,'{video:true}')); until(g,"mediaW()>0"); g.evaluate("document.querySelector('dialog[open]')?.close()")
    c=g.context.new_cdp_session(g); c.send('Emulation.setCPUThrottlingRate',{'rate':6})
    g.evaluate("""()=>{window.T0=(t,ps)=>{const s=$('session'),a=ps.map((q,i)=>new Touch({identifier:i+1,target:s,clientX:q[0],clientY:q[1]}));s.dispatchEvent(new TouchEvent(t,{bubbles:true,cancelable:true,touches:t==='touchend'?[]:a,changedTouches:a}))}}""")
    show=lambda n,r: print(f"   {n}: {r['n']} frames, middle {r['mid']:.0f} ms, 95% {r['p95']:.0f} ms, longest {r['max']:.0f} ms, held up {r['long'][:6]}")
    r=frames(g,"await sleep(1500)"); show('nothing moves',r); base=r
    r=frames(g,"T0('touchstart',[[150,400],[250,400]]);for(let i=0;i<120;i++){T0('touchmove',[[150-i,400-i/3],[250+i,400+i/3]]);await sleep(8)}T0('touchend',[[30,360]]);await sleep(400)"); show('two fingers zoom',r); ok('zooming keeps up on a slow phone',r['p95']<max(50,base['p95']*2.2) and max(r['long'] or [0])<150,r)
    ok('   it is zoomed in',g.evaluate("zoom.s>1.5"),g.evaluate("zoom.s"))
    r=frames(g,"let x=120;for(let k=0;k<3;k++){T0('touchstart',[[120,400]]);for(let i=0;i<60;i++){T0('touchmove',[[120+i*4*(k%2?-1:1)+(k%2?240:0),400]]);await sleep(8)}T0('touchend',[[300,400]]);await sleep(150)}"); show('the pointer pulls the picture along',r); ok('   and so does moving',r['p95']<max(50,base['p95']*2.2) and max(r['long'] or [0])<150,r)
    # files, without a PC behind them
    r=g.evaluate("""async()=>{const D=Drive;D.h={id:'x',name:'x'};D.path='C:\\\\p';D.parent='C:\\\\';D.places=[];D.link={up:true,dead:false,ask:()=>new Promise(()=>{}),blob:()=>new Promise(()=>{}),ready:async()=>{},close(){}};$('drive').showModal();
      D.list=Array.from({length:20000},(_,i)=>({n:'IMG_'+(i*7919%20000)+(i%3?'.jpg':'.txt'),s:i*999,m:1.7e9+i}));const t=performance.now();D.draw(true);await new Promise(r=>requestAnimationFrame(()=>setTimeout(r)));return performance.now()-t}"""); print(f'   20,000 files: {r:.0f} ms'); ok('20,000 files show up within two seconds even there',r<2000,r)
    r=frames(g,"const m=$('dmain');for(let i=0;i<120;i++){m.scrollTop+=70;await sleep(8)}await sleep(200)"); show('scrolling them',r); ok('   and scroll',r['p95']<max(80,base['p95']*3) and max(r['long'] or [0])<450,r)
    r=frames(g,"const o=[...$('dmain').querySelectorAll('.drow')].slice(0,40);for(const b of o){b.click===0;Drive.toggle(b);await sleep(16)}Drive.pickNone()"); show('picking',r); ok('   and picking doesn\'t wait',max(r['long'] or [0])<200,r)
    r=g.evaluate("(()=>{const t=performance.now();for(const e of Drive.shown)Drive.pick.add(e);Drive.bar();Drive.pickNone();return performance.now()-t})()"); ok('   all of them at once',r<700,r)
    ok('no errors',not errs(g),errs(g)[:3])
done()
