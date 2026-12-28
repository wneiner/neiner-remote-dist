# A browser that makes the page smaller for its keyboard, as Firefox does on a phone. Works in every browser.
from qa import *
seed.seed()
INIT="(()=>{Object.defineProperty(navigator,'virtualKeyboard',{value:undefined,configurable:true});Object.defineProperty(navigator,'maxTouchPoints',{value:5});const m=window.matchMedia.bind(window);window.matchMedia=q=>/pointer:\\s*coarse/.test(q)?Object.assign(Object.create(null),{matches:true,media:q,addEventListener(){},removeEventListener(){}}):m(q)})();"
with sync_playwright() as p:
    for W,H,K in [(1224,818,340),(390,844,330),(844,390,190)]:
        g=page(p,W,H,BROWSER!='firefox',init=INIT); login(g); ok(f'{W}x{H}: a session',session(g,'{"video":true}')); g.evaluate("()=>{closeAllDialogs();closeBar()}"); until(g,"mediaW()>0"); g.wait_for_timeout(300); ok('   taken for a phone',g.evaluate("touchOnly"))
        PIC="(()=>{const{cr}=layout();return{w:cr.w*zoom.s,py:(cr.y+remotePos.y*cr.h)*zoom.s+zoom.y,top:cr.y*zoom.s+zoom.y,keys:$('xkeys').hidden?innerHeight:$('xkeys').getBoundingClientRect().top,edge:edge.getBoundingClientRect().bottom,s:zoom.s,h:cr.h*zoom.s}})()"
        for y in (62000,2000):
            g.evaluate("y=>{setRemote([32000,y]);applyZoom()}",y); a=g.evaluate(PIC); g.evaluate("toggleKbd()"); g.wait_for_timeout(80); g.set_viewport_size({'width':W,'height':H-K}); g.wait_for_timeout(500); b=g.evaluate(PIC)
            ok('   the picture never gets smaller',b['w']>=a['w']-1,(a,b)); ok('   and the pointer stays in sight above the keys',0<=b['py']<=b['keys'],b); ok('   the tab too',b['edge']<=b['keys']+1,b); ok('   the keys sit at the bottom',abs(g.evaluate("$('xkeys').getBoundingClientRect().bottom-innerHeight"))<2)
            n=g.evaluate("(()=>{const{cr}=layout();return toNorm(innerWidth/2,(cr.y+remotePos.y*cr.h)*zoom.s+zoom.y)[1]})()"); ok('   what is touched is what is meant',abs(n-y)<400,(n,y))
            if y==2000: g.evaluate("kbd.blur()"); g.wait_for_timeout(60); c=g.evaluate(PIC); ok('   closing it doesn\'t shrink the picture on the way',c['w']>=a['w']-1,(a,c))
            g.set_viewport_size({'width':W,'height':H}); g.wait_for_timeout(700); c=g.evaluate(PIC); ok('   afterwards all is as before',not g.evaluate("S.kbOpen") and abs(c['w']-a['w'])<1 and abs(c['top']-a['top'])<1 and g.evaluate("stage.style.height===''"),(a,c))
        g.evaluate("()=>{toggleKbd();rx.keys.length=0}"); g.wait_for_timeout(100); g.keyboard.insert_text('hello'); g.wait_for_timeout(120); r=g.evaluate("rx.keys.splice(0)"); ok('   typing arrives',bytes(b for m in r if m[0]==6 for b in m[1:])==b'hello',r)
        g.evaluate("()=>{const n=kbd.value.length;kbd.setSelectionRange(n-2,n-2)}"); g.wait_for_timeout(200); r=g.evaluate("rx.keys.splice(0)"); ok('   sliding along the space bar moves their cursor',[m[2]+m[3]*256 for m in r if m[0]==5 and m[1]==1]==[0xE04B]*2,r)
        g.keyboard.press('Backspace'); g.wait_for_timeout(120); r=g.evaluate("rx.keys.splice(0)"); ok('   Backspace there',[m[2] for m in r if m[0]==5 and m[1]==1]==[14],r); g.evaluate("kbd.blur()"); g.wait_for_timeout(100)
        g.evaluate("toggleKbd()"); g.set_viewport_size({'width':W,'height':H-K}); g.wait_for_timeout(300); g.set_viewport_size({'width':H,'height':max(260,W-K)}); g.wait_for_timeout(400); b=g.evaluate(PIC); ok('   turning the phone with the keyboard open',0<=b['py']<=b['keys'] and g.evaluate("layout().W===innerWidth"),b); g.evaluate("kbd.blur()"); g.set_viewport_size({'width':H,'height':W}); g.wait_for_timeout(800); ok('   and closing it then',g.evaluate("layout().H===innerHeight&&zoom.s===1"))
        ok('   no script errors',not errs(g),errs(g)); g.context.close()
done()
