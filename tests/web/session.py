# A session: Wi-Fi blips, junk from the PC, clipboard, typing, files, back button.
from qa import *
seed.seed(); only=sys.argv[1:] 
def T(k): return not only or k in only
def big(n): return ''.join(chr(97+i%26) if i%80 else '\n' for i in range(n))
with sync_playwright() as p:
    g=page(p); login(g); ok('session opens',session(g)); g.wait_for_timeout(300)
    if T('net'):
        g.evaluate("()=>{dispatchEvent(new Event('offline'))}"); g.wait_for_timeout(200); a=g.is_visible('#overlay'); g.evaluate("()=>{dispatchEvent(new Event('online'))}"); g.wait_for_timeout(1500)
        ok('C2 a two-second Wi-Fi blip doesn\'t leave the screen covered',a and not g.is_visible('#overlay'),g.inner_text('#overlay'))
        g.evaluate("hideOverlay()")
    if T('mon'):
        g.evaluate("()=>{HostPref.set('a1',{monitor:1});window.infoPatch={monitors:[{i:0,w:1920,h:1080,primary:true}],monitor:0};sendSettings();S.awaitEcho=now()-4000;H.ctl.send(JSON.stringify(INFO()))}"); g.wait_for_timeout(500)
        ok('S19 unplugged monitor: no "someone else" message when alone','Someone else' not in g.inner_text('#stoast') if g.is_visible('#stoast') else True,g.inner_text('#stoast') if g.is_visible('#stoast') else '')
        g.evaluate("()=>{HostPref.set('a1',{monitor:0});window.infoPatch={};sendSettings();H.ctl.send(JSON.stringify(INFO()))}"); g.wait_for_timeout(300)
    if T('clip'):
        for n in [1000,60000,70000,300000]:
            t=big(n); g.evaluate("t=>{rx.ctl.length=0;Panels.open('share');$('clipIn').value=t;}",t); g.evaluate("()=>{try{sendTypedClip()}catch(e){window.__e=String(e)}}"); g.wait_for_timeout(700)
            got=g.evaluate("()=>rx.ctl.filter(m=>m.cmd==='clip').map(m=>m.text).join('')"); ok(f'C12 {n} characters reach their clipboard',got==t,(len(got),g.evaluate("window.__e"),g.inner_text('#stoast')))
            ok('   in messages under 64 KB',g.evaluate("rx.ctl.filter(m=>m.cmd==='clip').every(m=>JSON.stringify(m).length<65000)"))
        g.evaluate("Panels.closeAll()")
    if T('type'):
        t=big(20000); g.evaluate("t=>{rx.keys.length=0;typeText(t.replaceAll('\\n',' '))}",t); g.wait_for_timeout(500)
        got=g.evaluate("()=>{const d=new TextDecoder();return rx.keys.filter(m=>m[0]===6).map(m=>[m.length,d.decode(new Uint8Array(m.slice(1)))])}"); ok('A18 20,000 pasted characters all typed',''.join(x[1] for x in got)==t.replace('\n',' ') and max(x[0] for x in got)<=8192,[x[0] for x in got][:9])
    if T('input'):
        g.evaluate("rx.keys.length=0"); bb=g.locator('#video').bounding_box(); g.mouse.move(400,400); g.mouse.down(); g.wait_for_timeout(50); g.evaluate("()=>MEDIA.dispatchEvent(new PointerEvent('pointercancel',{pointerId:1,pointerType:'mouse',bubbles:true,button:0}))"); g.wait_for_timeout(200)
        ok('C14 an interrupted drag lets go of the button',g.evaluate("rx.keys.some(m=>m[0]===3&&m[1]===0&&m[2]===0)"),g.evaluate("rx.keys")); g.mouse.up()
        g.evaluate("()=>{window.__shot=0;const o=screenshot;screenshot=()=>{window.__shot++};}")
        g.evaluate("()=>MEDIA.dispatchEvent(Object.defineProperty(new KeyboardEvent('keydown',{code:'KeyS',key:'\u015a',ctrlKey:true,altKey:true,shiftKey:true,bubbles:true,cancelable:true}),'getModifierState',{value:k=>k==='AltGraph'}))"); ok('C15 AltGr+Shift+S types a letter instead of taking a screenshot',g.evaluate("window.__shot")==0)
        g.evaluate("rx.keys.length=0"); g.keyboard.down('a'); g.evaluate("dispatchEvent(new Event('blur'))"); g.wait_for_timeout(100); ok('leaving the window lets go of keys',g.evaluate("rx.keys.some(m=>m[0]===5&&m[1]===0&&m[2]===30)&&rx.keys.some(m=>m[0]===7)"),g.evaluate("rx.keys")); g.keyboard.up('a')
    if T('locks'):
        KEY="([t,o,m])=>{const e=new KeyboardEvent(t,{bubbles:true,cancelable:true,...o});Object.defineProperty(e,'getModifierState',{value:k=>(m||[]).includes(k)});MEDIA.dispatchEvent(e);return e.defaultPrevented}"
        def key(o,m=(),t=('keydown','keyup')): [g.evaluate(KEY,[x,o,list(m)]) for x in t]
        def got(): g.wait_for_timeout(80); return g.evaluate("()=>{const r=rx.keys.concat();rx.keys.length=0;return r}")
        A=dict(code='KeyA',key='a'); dn,up=[5,1,30,0],[5,0,30,0]
        g.evaluate("dispatchEvent(new Event('blur'))"); got(); key(A); r=got(); ok('the first letter tells the PC how Caps Lock is here',r==[[8,1,0],dn,up],r)
        key(A); r=got(); ok('   once, not with every key',r==[dn,up],r)
        key(dict(code='KeyA',key='A'),['CapsLock']); r=got(); ok('   Caps Lock turned on here while looking elsewhere: follows',r==[[8,1,1],dn,up],r)
        key(dict(code='CapsLock',key='CapsLock'),['CapsLock']); key(A); r=got(); ok('   pressing Caps Lock goes through, then is made sure of',r==[[5,1,58,0],[5,0,58,0],[8,1,0],dn,up],r)
        key(dict(code='Numpad7',key='7')); r=got(); ok('a number pad digit turns Num Lock on over there',r[0]==[8,2,2] and len(r)==3,r); key(dict(code='Numpad7',key='Home')); r=got(); ok('   and Home on the pad turns it off',r[0]==[8,2,0],r)
        key(dict(code='Numpad7',key='Home',shiftKey=True)); r=got(); ok('   but not Shift with a digit',[x[0] for x in r]==[5,5],r)
        g.evaluate("dispatchEvent(new Event('blur'))"); got(); key(A); r=got(); ok('coming back to the window: told again',r[0]==[8,1,0],r)
        TXT="()=>{const d=new TextDecoder();const r=rx.keys.filter(m=>m[0]===6).map(m=>d.decode(new Uint8Array(m.slice(1))));rx.keys.length=0;return r}"
        for ch in ('é','A','\U0001F600'[0]): key(dict(code='',key=ch),(),('keydown','keypress','keyup'))
        g.evaluate("()=>{for(const k of ['\\ud83d','\\ude00'])MEDIA.dispatchEvent(new KeyboardEvent('keypress',{code:'',key:k,bubbles:true,cancelable:true}))}"); g.wait_for_timeout(80); r=g.evaluate(TXT); ok('text from a password manager or a touch keyboard arrives, emoji too',r==['é','A','\U0001F600','\U0001F600'],r)
        for k in ('Enter','Tab','Backspace'): key(dict(code='',key=k))
        r=got(); ok('   and its Enter, Tab and Backspace',[x[2] for x in r]==[28,28,15,15,14,14],r)
        key(dict(code='',key='Control'),(),('keydown',)); key(dict(code='',key='v',ctrlKey=True)); key(dict(code='',key='Control'),(),('keyup',)); r=[x[1:3] for x in got() if x[0]==5]; ok('   and its Ctrl+V',r==[[1,29],[1,47],[0,47],[0,29]],r)
        ok('nothing left held down',g.evaluate("down.size")==0)
    if T('odd'): # a list of routes that makes no sense, and a browser without video connections
        x=page(p); login(x); ok('a garbled list of routes: connects without it',session(x,'{"ice":[{"urls":["turn::3478?transport=udp"],"username":"u","credential":"p"}]}')); ok('   no script errors',not errs(x),errs(x))
        x.evaluate("()=>{disconnect();log.length=0;window.__R=RTCPeerConnection;window.RTCPeerConnection=undefined}"); x.wait_for_timeout(400); x.evaluate("startSession({id:'a1',name:'x'})"); ok('no video connections in this browser: says so',until(x,"/turned off/.test($('ovText').textContent)&&!$('ovRetry').hidden",3000),x.inner_text('#overlay')); ok('   and the PC is left alone',x.evaluate("!log.includes('connect')"))
        x.evaluate("()=>{window.RTCPeerConnection=function(c){if(c?.bundlePolicy)throw new Error('blocked');return new __R(c)}}"); x.click('#ovRetry'); ok('blocked by an add-on: says so',until(x,"/turned off/.test($('ovText').textContent)&&!$('ovRetry').hidden",5000),x.inner_text('#overlay')); ok('   and the PC is told',until(x,"log.includes('bye')",3000),x.evaluate("log"))
        x.evaluate("()=>{window.RTCPeerConnection=function(c){const pc=new __R(c);if(c?.bundlePolicy)Object.defineProperty(pc,'ontrack',{set(){throw new Error('odd browser')}});return pc}}"); x.click('#ovRetry'); ok('anything else that goes wrong: no endless spinner',until(x,"/Something went wrong/.test($('ovText').textContent)&&!$('ovRetry').hidden",5000),x.inner_text('#overlay'))
        x.evaluate("()=>{window.RTCPeerConnection=__R}"); x.click('#ovRetry'); ok('   Retry works once it is fixed',until(x,"S.connected",15000)); x.context.close()
    if T('gone'): # the line breaks while this device is fine
        FAKE="()=>{log.length=0;Object.defineProperty(S.pc,'connectionState',{get:()=>'disconnected',configurable:true});onPcState('disconnected')}"
        g.evaluate("closeAllDialogs()"); g.evaluate(FAKE); t0=time.time(); ok('the PC never comes back to this session: a new one by itself',until(g,"log.includes('connect')&&S.connected",16000),g.evaluate("log")); ok('   after about seven seconds',6<time.time()-t0<11,time.time()-t0)
        g.evaluate(FAKE); g.evaluate("()=>{setTimeout(reoffer,3000)}"); g.wait_for_timeout(4500); g.evaluate("()=>{delete S.pc.connectionState;onPcState('connected')}"); g.wait_for_timeout(5000); ok('the PC does come back to it: the session stays',g.evaluate("!log.includes('connect')&&S.connected"),g.evaluate("log"))
        g.evaluate("netDown=true"); g.evaluate(FAKE); g.wait_for_timeout(8500); ok('this device is offline: keeps waiting',g.evaluate("!log.includes('connect')"),g.evaluate("log")); g.evaluate("()=>{netDown=false;delete S.pc.connectionState;onPcState('connected')}"); g.wait_for_timeout(300)
    if T('late'):
        x=page(p); login(x); t0=time.time(); ok('addresses that come after (and before) the offer: connects',session(x,'{"late":true}')); ok('   quickly',time.time()-t0<4,time.time()-t0)
        x.evaluate("()=>{log.length=0;Object.defineProperty(S.pc,'connectionState',{get:()=>'disconnected',configurable:true});onPcState('disconnected');reoffer()}"); ok('   and after a dropped line too',until(x,"log.includes('answer')",6000)); x.evaluate("()=>{delete S.pc.connectionState}"); x.wait_for_timeout(500); ok('   no script errors',not errs(x),errs(x)); x.context.close()
    if T('junk'):
        g.evaluate(r"""()=>{for(const m of ['','{','null','[]','5','"x"','{}','{"t":5}','{"t":"info"}','{"t":"info","monitors":5,"settings":7}','{"t":"info","monitors":[null,{"i":0}]}','{"t":"tiles"}','{"t":"tiles","w":1e9,"h":1e9,"size":0,"g":1}','{"t":"tiles","w":-1,"h":"x","size":128,"g":1}','{"t":"stale"}','{"t":"stale","i":5,"g":1}','{"t":"stale","i":[99999,-1,"x"],"g":1}','{"t":"shape"}','{"t":"shape","id":1,"w":32,"h":32,"rgba":"!!!"}','{"t":"shape","id":{},"w":1e9,"h":1,"rgba":"AAAA"}','{"t":"hstats"}','{"t":"hstats","fps":"x","target":"y"}','{"t":"pong","ts":"x"}','{"t":"log"}','{"t":"log","which":"__proto__","data":5}','{"t":"ocr"}','{"t":"clip"}','{"t":"clip","text":5}','{"t":"toast"}','{"t":"chat"}'])H.ctl.send(m);
          for(const b of [new ArrayBuffer(0),new ArrayBuffer(3),new Uint8Array([1,0,0,0,0,0,1,2,3]).buffer])H.sharp.send(b);H.sharp.send('text');
          for(const b of [new ArrayBuffer(0),new Uint8Array([0x81,1]).buffer,new Uint8Array(40).buffer])H.input.send(b);H.input.send('x');
          for(const m of ['','{','null','5','{"ls":null}','{"ls":5}','{"ls":"C:\\\\","entries":5}','{"ls":"C:\\\\","entries":[null,5,{"name":5}]}','{"meta":null}','{"end":true}','{"put_ok":1}','{"error":5}'])H.file.send(m);H.file.send(new ArrayBuffer(9));}""")
        g.wait_for_timeout(800); ok('S13 junk from a PC causes no error',not errs(g),errs(g)); ok('   and the session goes on',g.evaluate("S.connected&&S.ctl.readyState==='open'")); g.errs.clear(); g.evaluate("()=>{closeAllDialogs();H.ctl.send(JSON.stringify(INFO()))}")
    if T('up'):
        g.evaluate("""()=>{window.saved=[];const n=notify;notify=(m,o)=>{saved.push(m);n(m,o)};window.onHost=(l,d)=>{if(l!=='file'||typeof d!=='string')return;const m=JSON.parse(d);if(m.put){window.cur=m}if(m.end){const c=window.cur;if(c.put==='a.txt')setTimeout(()=>H.file.send(JSON.stringify({put_ok:'C:/a.txt',name:'a.txt',id:c.id})),400);else setTimeout(()=>H.file.send(JSON.stringify({put_ok:'C:/b.txt',name:'b.txt',id:c.id})),1500)}};
          uploadFiles([new File(['aaa'],'a.txt'),new File([new Uint8Array(3e6)],'b.txt')]);}"""); g.wait_for_timeout(150); g.evaluate("Xfer.cancel()"); g.wait_for_timeout(700)
        ok('C20 late answer for a cancelled file isn\'t taken for the next one',not any('Saved a.txt' in s for s in g.evaluate("saved")),g.evaluate("saved")); until(g,"saved.some(x=>/Saved b.txt/.test(x))",15000); ok('   next file finishes by itself',any('Saved b.txt' in s for s in g.evaluate("saved")),g.evaluate("saved"))
    if T('loop'):
        g.evaluate("()=>{log.length=0;window.__fl=setInterval(()=>{if(S.connected){onPcState('failed')}},30)}"); g.wait_for_timeout(12000); n=g.evaluate("log.filter(x=>x==='connect').length"); g.evaluate("clearInterval(__fl)"); ok('C13 a PC that drops right after connecting isn\'t hammered',n<=8,f'{n} tries in 12 s'); until(g,"S.connected",20000)
    if T('dbl'):
        g.evaluate("disconnect()"); g.wait_for_timeout(500); g.evaluate("log.length=0"); g.locator('.host.on >> text=Connect').first.dblclick(); g.wait_for_timeout(1500); ok('S11 double-click on Connect opens one session',g.evaluate("log.filter(x=>x==='connect').length")==1,g.evaluate("log"))
        g.evaluate("disconnect()"); g.wait_for_timeout(400); g.evaluate("log.length=0"); g.evaluate("()=>{startSession({id:'a1',name:'x'});setTimeout(()=>disconnect(),30)}"); g.wait_for_timeout(2500); ok('S12 leaving while connecting: stays on the list, PC told',g.is_visible('#hosts') and 'bye' in g.evaluate("log"),(g.evaluate("log")))
    if T('back'):
        g.evaluate("startSession({id:'a1',name:'x'})"); until(g,"S.connected",15000); g.evaluate("history.back()"); g.wait_for_timeout(300); ok('S24 back asks first',g.is_visible('#ask')); g.click('#askNo'); g.wait_for_timeout(200); ok('   stay keeps the session',g.evaluate("S.connected&&inSession")); g.evaluate("history.back()"); g.wait_for_timeout(200); g.click('#askYes'); g.wait_for_timeout(500); ok('   leave goes to the list',g.is_visible('#hosts')); 
        g.evaluate("startSession({id:'a1',name:'x'})"); until(g,"S.connected",15000); g.evaluate("sessionExpired()"); g.wait_for_timeout(300); ok('S25 sign-in ran out during a session: sign-in screen',g.is_visible('#login') and not g.is_visible('#session')); login(g); ok('   and back to the list',g.is_visible('#hosts')); g.evaluate("startSession({id:'a1',name:'x'})"); ok('   next session works',until(g,"S.connected",15000))
    if T('words'):
        src=open(ROOT+'worker/client.html').read(); bad=re.findall(r'[^"`>]*(?:under More|in More|Open More|More, )[^"`<]*',src); ok('C8 no directions to a "More" menu that no longer exists',not bad,bad)
    ok('no script errors',not errs(g),errs(g)); done()
