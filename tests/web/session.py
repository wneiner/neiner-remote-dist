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
    if T('upd'): # an old PC is brought up to date by the page
        def old(user='mom',secure='false',ver='0.3.9'):
            x=page(p); login(x); x.evaluate('('+HOST+')({})'); x.evaluate("([u,s,v])=>{window.infoPatch={version:v,user:u,secure:s==='true'};window.typed=[];const d=new TextDecoder();window.up=null;window.onHost=(l,e)=>{if(l==='file'){if(typeof e==='string'){const m=JSON.parse(e);if(m.put){up=m;up.got=0}if(m.end)setTimeout(()=>H.file.readyState==='open'&&H.file.send(JSON.stringify({put_ok:'C:\\\\Users\\\\Mom K\\\\Downloads\\\\'+up.put,name:up.put})),100)}else if(up)up.got+=e.byteLength}if(l==='keys'){const b=new Uint8Array(e);typed.push(b[0]===6?d.decode(b.slice(1)):b[0]===5?(b[1]?'+':'-')+(b[2]|b[3]<<8).toString(16):b[0])}}}",[user,secure,ver]); return x
        x=old(); x.evaluate("void Upd.ask({id:'a1',name:'Mom PC',online:true,info:{version:'0.3.9',user:'mom'}})"); x.wait_for_timeout(200); ok('update an old PC: asks first','Update Mom PC now' in x.inner_text('#ask')); x.click('#askYes')
        ok('   sends the new version',until(x,"up?.got>0&&up.got===up.size",20000),x.evaluate("JSON.stringify(up)")); ok('   as an installer for this PC',re.match(r'neiner-remote-setup-[A-Z2-7-]{14}\.exe$',x.evaluate("up.put")) is not None,x.evaluate("up.put"))
        ok('   starts it from the Run box',until(x,"typed.some(t=>/install -quiet -server http/.test(t))",8000),x.evaluate("typed")); t=x.evaluate("typed"); i=[k for k,v in enumerate(t) if 'install -quiet' in str(v)][0]; ok('   Windows+R first, the whole path in quotes, Enter after',t[:i][-8:]==['+e05b','+13','-13','-e05b','+1d','+1e','-1e','-1d'] and t[i]=='"C:\\Users\\Mom K\\Downloads\\'+x.evaluate("up.put")+'" install -quiet -server http://localhost:8790' and until(x,"typed.slice(-2).join()==='+1c,-1c'",2000),t)
        x.screenshot(path='/tmp/nr-upd.png'); ok('   says what may be needed there',until(x,"/press Yes/.test($('updMsg').textContent)&&!$('updYes').hidden",3000)); ok('   and answers the question itself',until(x,"typed.join().includes('+38,+15,-15,-38')",6000),x.evaluate("typed"))
        x.evaluate("()=>{window.infoPatch={version:VERSION,user:'mom'};H.ctl.send(JSON.stringify({t:'bye',reason:'neiner//remote on that PC is restarting'}));setTimeout(killHost,100)}"); ok('   comes back by itself and says it is done',until(x,"/is up to date/.test($('updT').textContent)&&S.connected",20000),x.inner_text('#upd')); ok('   nothing left to press',x.evaluate("$('updYes').hidden&&$('updAgain').hidden&&$('updLink').hidden")); x.click('#updX'); ok('   the card closes, the session stays',x.evaluate("$('upd').hidden&&S.connected")); ok('   no script errors',not errs(x),errs(x)); x.context.close()
        x=old(user=''); x.evaluate("void Upd.ask({id:'a1',name:'Mom PC',online:true,info:{version:'0.3.9',user:''}})"); ok('nobody signed in there: says so, touches nothing',until(x,"/Nobody is signed in/.test($('toast').textContent)",2000) and not x.evaluate("inSession")); x.context.close()
        x=old(secure='true'); x.evaluate("void Upd.run({id:'a1',name:'Mom PC',info:{version:'0.3.9',user:'mom'}})"); ok('locked: waits for someone to sign in',until(x,"/locked there/.test($('updMsg').textContent)",9000),x.inner_text('#upd')); x.wait_for_timeout(1500); ok('   without sending anything',x.evaluate("up===null&&!typed.some(t=>t==='+e05b')"),x.evaluate("typed")); x.evaluate("()=>{window.infoPatch.secure=false;H.ctl.send(JSON.stringify(INFO()))}"); ok('   and then goes on',until(x,"up?.got>0",15000)); x.evaluate("disconnect()"); x.wait_for_timeout(300); ok('   leaving stops it',x.evaluate("$('upd').hidden&&!inSession")); n=x.evaluate("typed.length"); x.wait_for_timeout(2500); ok('   for good',x.evaluate("typed.length")==n and not errs(x),errs(x)); x.context.close()
        x=old(); x.evaluate("hostUp=false"); x.evaluate("void Upd.run({id:'a1',name:'Mom PC',info:{version:'0.3.9',user:'mom'}})"); ok('it is off after all: says so and offers a link',until(x,"/Couldn't connect/.test($('updMsg').textContent)&&!$('updAgain').hidden&&!$('updLink').hidden",20000),x.inner_text('#upd')); x.evaluate("hostUp=true"); x.click('#updAgain'); ok('   Try again starts over',until(x,"up?.got>0",15000)); x.evaluate("Upd.hide()"); x.click('#updLink') if x.is_visible('#updLink') else x.evaluate("()=>{Upd.name='Mom PC';$('updLink').click()}"); ok('   Send a link instead opens that',until(x,"$('addpcDlg').open&&$('addpcName').value==='Mom PC'",4000)); x.context.close()
    if T('slow'): # a folder that never answers
        x=page(p); login(x); session(x); x.evaluate("()=>{window.asked=[];window.onHost=(l,d)=>{if(l==='file'&&typeof d==='string')asked.push(JSON.parse(d).ls)};Panels.open('files');Files.ls('Z:\\\\gone')}")
        ok('a folder that never answers: says so and offers a way on',until(x,"$('flist').innerText.includes(\"isn't answering\")&&$$('#flist .frow').length===2",16000),x.inner_text('#flist'))
        x.click("#flist .frow:has-text('This PC')"); ok('   Go to This PC asks for the drives',until(x,"asked.at(-1)==='drives'",3000),x.evaluate('asked'))
        x.evaluate("()=>H.file.send(JSON.stringify({ls:'drives',parent:'drives',entries:[{name:'C:\\\\',dir:true},{name:'Z:\\\\',dir:true}]}))"); ok('   and shows them',until(x,"$$('#flist .frow').length===2&&$('flist').innerText.includes('Z:')",3000),x.inner_text('#flist'))
        ok('   Share stays marked while files are open',x.evaluate("$('bar').querySelector('[data-act=share]').classList.contains('on')")); x.wait_for_timeout(12500); ok('   no late complaint after an answer',"answering" not in x.inner_text('#flist'),x.inner_text('#flist')); ok('   no script errors',not errs(x),errs(x)); x.context.close()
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
