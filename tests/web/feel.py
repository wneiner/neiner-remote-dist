# The keyboard that opens by itself in text boxes, and how the zoomed picture moves.
from qa import *
seed.seed()
with sync_playwright() as p:
    g=page(p,412,860,touch=True); login(g); ok('connected',session(g,'{video:true}')); until(g,"mediaW()>0"); g.evaluate("document.querySelector('dialog[open]')?.close()")
    tap=lambda x,y: g.touchscreen.tap(x,y)
    asked=lambda: g.evaluate("rx.ctl.filter(m=>m.cmd==='typing?').map(m=>m.id)")
    said=lambda on,n=None: g.evaluate("([on,n])=>H.ctl.send(JSON.stringify({t:'typing',on,n:n??Kb.asked}))",[on,n])
    tap(200,400); ok('a tap asks whether that is a place to type',until(g,"rx.ctl.some(m=>m.cmd==='typing?')"),g.evaluate("rx.ctl")); said(False); g.wait_for_timeout(300); ok('   no: nothing opens',g.evaluate("!S.kbOpen"))
    tap(210,410); g.wait_for_timeout(150); said(True); ok('   yes: the keyboard opens',until(g,"S.kbOpen&&document.activeElement===kbd"))
    n=len(asked()); tap(200,300); ok('a tap elsewhere asks again',until(g,f"rx.ctl.filter(m=>m.cmd==='typing?').length>{n}")); said(False); ok('   and puts it away',until(g,"!S.kbOpen"))
    tap(210,410); g.wait_for_timeout(150); said(True,g.evaluate("Kb.asked-1")); g.wait_for_timeout(300); ok('an answer to an earlier tap is ignored',g.evaluate("!S.kbOpen"))
    g.evaluate("toggleKbd()"); until(g,"S.kbOpen"); n=len(asked()); tap(200,300); g.wait_for_timeout(300); ok('one that was opened by hand stays',g.evaluate("S.kbOpen") and len(asked())==n); g.evaluate("toggleKbd()"); until(g,"!S.kbOpen")
    g.evaluate("Prefs.set('autoKb',false)"); n=len(asked()); tap(200,300); g.wait_for_timeout(300); ok('switched off, it leaves you alone',len(asked())==n); g.evaluate("Prefs.set('autoKb',true)")
    g.evaluate("S.info.version='0.5.0'"); tap(200,300); g.wait_for_timeout(300); ok('an older PC is not asked',len(asked())==n); g.evaluate("S.info.version=VERSION")
    # movement
    g.evaluate("""()=>{zoom.s=3;cam.ease=0;setRemote([32768,32768]);applyZoom();followCursor();camSet();placeRemoteCursor();
      window.fr=[];window.rec=true;const f=()=>{const m=new DOMMatrix(getComputedStyle(stage).transform);fr.push([performance.now(),m.e,m.f]);if(rec)requestAnimationFrame(f)};requestAnimationFrame(f);
      const s=$('session'),T0=(t,x,y)=>s.dispatchEvent(new TouchEvent(t,{bubbles:true,cancelable:true,touches:t==='touchend'?[]:[new Touch({identifier:1,target:s,clientX:x,clientY:y})],changedTouches:[new Touch({identifier:1,target:s,clientX:x,clientY:y})]}));
      return new Promise(r=>{let x=120,i=0;T0('touchstart',x,400);const k=setInterval(()=>{x+=6;T0('touchmove',x,400);if(++i>40){clearInterval(k);T0('touchend',x,400);setTimeout(()=>{rec=false;r()},900)}},12)})}""")
    fr=g.evaluate("fr"); d=[abs(b[1]-a[1]) for a,b in zip(fr,fr[1:])]; mv=[x for x in d if x>.05]; turn=sum(1 for a,b,c in zip(fr,fr[1:],fr[2:]) if (b[1]-a[1])*(c[1]-b[1])<-.01)
    print(f'   {len(mv)} steps, biggest {max(d):.1f} px, sum {sum(d):.0f}'); ok('the zoomed picture follows the pointer',sum(d)>60,sum(d)); ok('   in one direction, without jumps',turn==0 and max(d)<max(40,4*sum(mv)/max(1,len(mv))),(turn,max(d)))
    ok('   comes to rest exactly where it belongs',g.evaluate("!cam.raf&&cam.x===zoom.x&&cam.y===zoom.y&&!stage.style.willChange")); ok('   with the pointer in view',g.evaluate("(()=>{const {cr,W}=layout(),x=(cr.x+remotePos.x*cr.w)*zoom.s+zoom.x;return x>20&&x<W-20})()"))
    a=g.evaluate("(()=>{cam.ease=0;const {cr}=layout(),n=toNorm(200,300);return [n[0]/65535*cr.w*zoom.s+cr.x*zoom.s+zoom.x,n[1]/65535*cr.h*zoom.s+cr.y*zoom.s+zoom.y]})()"); ok('a tap lands where the picture shows it',abs(a[0]-200)<1 and abs(a[1]-300)<1,a)
    g.emulate_media(reduced_motion='reduce'); g.evaluate("cam.ease=95;zoom.s=1;applyZoom()"); ok('without animations when the phone asks for that',g.evaluate("cam.s===1&&!cam.raf"))
    ok('no errors',not errs(g),errs(g)[:3])
done()
