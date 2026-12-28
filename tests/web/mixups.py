# Things that must not get mixed up: two PCs, an old answer and a new window, a touch that was taken away, two viewers.
from qa import *
import fakepc
seed.seed()
with sync_playwright() as p:
    # ---- the program list of one PC never shows up at another
    a=fakepc.PC('a1','wtbpc'); b=fakepc.PC('b2','Office PC'); time.sleep(1)
    g=page(p); login(g); until(g,"['a1','b2'].every(i=>allHosts.find(h=>h.id===i)?.online&&allHosts.find(h=>h.id===i).info.version==='0.4.0')",20000)
    g.evaluate("""()=>{const real=runAndWait; window.late=[]; window.sent=[]; runAndWait=(id,cmd,o)=>{sent.push([id,cmd,o?.arg]);if(cmd!=='programs')return cmd==='end'?Promise.resolve('Ended.'):real(id,cmd,o);return new Promise(r=>late.push({id,r}))};
      window.answer=(id,exe)=>{const i=late.findLastIndex(x=>x.id===id);if(i<0)return false;late.splice(i,1)[0].r(JSON.stringify({cpu:1,used:1,total:8,programs:[{exe,name:exe,cpu:1,mem:100,n:1,ids:['7.a']},{exe:'z.exe',name:'z',cpu:0,mem:900,n:1,ids:['8.b']}]}));return true}}""")
    H="allHosts.find(h=>h.id==='%s')"
    g.evaluate("manageHost("+H%'a1'+",'programs')"); g.wait_for_timeout(200); g.evaluate("$('mgDlg').close()"); g.wait_for_timeout(200)
    g.evaluate("manageHost("+H%'b2'+",'programs')"); g.wait_for_timeout(200); g.evaluate("answer('b2','office.exe')"); g.wait_for_timeout(200); g.evaluate("answer('a1','mom.exe')"); g.wait_for_timeout(200)
    g.evaluate("[...document.querySelectorAll('#mgPane [role=radio]')].find(b=>b.textContent==='Memory').click()"); g.wait_for_timeout(100); t=g.inner_text('#mgPane'); ok('a late list of another PC is dropped','office.exe' in t and 'mom.exe' not in t,t)
    n=g.evaluate("sent.length"); g.evaluate("$('mgDlg').close()"); g.wait_for_timeout(5600); ok('a closed window asks for nothing more',g.evaluate("sent.length")==n)
    g.evaluate("manageHost("+H%'b2'+",'programs')"); g.wait_for_timeout(200); g.evaluate("answer('b2','office.exe')"); g.wait_for_timeout(200); g.click("[aria-label='End office.exe']"); g.click('#askYes'); g.wait_for_timeout(300); e=[x for x in g.evaluate("sent") if x[1]=='end']; ok('End says which ones it means',e and json.loads(e[-1][2])=={'exe':'office.exe','ids':['7.a']},e)
    g.click("[aria-label='End z']"); g.wait_for_timeout(150); g.evaluate("$('mgDlg').close()"); g.evaluate("$('askYes').closest('dialog').open&&$('askYes').click()"); g.wait_for_timeout(300); ok('closing the window takes the question with it',len([x for x in g.evaluate("sent") if x[1]=='end'])==1,g.evaluate("sent"))
    g.wait_for_timeout(200); g.evaluate("manageHost("+H%'b2'+",'programs')"); g.wait_for_timeout(200); g.evaluate("answer('b2','office.exe')"); g.wait_for_timeout(200); g.evaluate("Mg.at-=70000"); g.click("[aria-label='End office.exe']"); g.wait_for_timeout(200); ok('an old list ends nothing',not g.evaluate("$('askYes').closest('dialog').open") and len([x for x in g.evaluate("sent") if x[1]=='end'])==1); g.evaluate("closeAllDialogs()")
    # ---- a link that comes late belongs to the window that asked for it
    g.evaluate("""()=>{const real=api;window.links=[];api=(p,b,s)=>p==='/api/installer/link'?new Promise(r=>links.push({name:b.name,r})):real(p,b,s)}""")
    g.evaluate("$('addpc').click()"); g.fill('#addpcName','Mom'); g.evaluate("()=>{$('addpcLink').click();$('addpcForm').requestSubmit()}"); g.wait_for_timeout(200); ok('two quick taps make one link',g.evaluate("links.length")==1,g.evaluate("links.length")); g.click('#addpcCancel')
    g.evaluate("$('addpc').click()"); g.fill('#addpcName','Dad'); g.evaluate("links[0].r({url:'https://x/get/MOM'})"); g.wait_for_timeout(200); ok("Mom's link doesn't show up at Dad's",g.evaluate("$('addpcDlg').open") and 'MOM' not in g.inner_text('body')); g.select_option('#addpcOs','win'); g.click('#addpcLink'); g.wait_for_timeout(100); g.evaluate("links[1].r({url:'https://x/get/DAD'})"); g.wait_for_timeout(200); ok("Dad's does",'https://x/get/DAD' in g.inner_text('#gen')); g.evaluate("closeAllDialogs()")
    # ---- an old no doesn't sign out somebody who signed in since
    g.evaluate("""()=>{const f=fetch;window.held=null;window.fetch=(u,o)=>u==='/api/release'&&!held?new Promise(r=>held=r):f(u,o);loadRelease();token=token+' '}"""); g.evaluate("held(new Response('{}',{status:401}))"); g.wait_for_timeout(200); ok('a late no from before stays without effect',g.evaluate("!!token&&!$('hosts').hidden")); g.evaluate("token=token.trim()")
    a.stop=b.stop=True; ok('no script errors',not errs(g),errs(g)); g.context.close()

    # ---- one session, then another
    g=page(p); login(g); ok('session',session(g,'{"video":true}','Mom PC')); until(g,"mediaW()>0")
    g.evaluate("()=>{LOGS.service='secret of mom';LOGS.agent='x';renderLogs();$('logOut').hidden=false;$('clipIn').value='for mom';Object.defineProperty(navigator,'clipboard',{configurable:true,value:{readText:()=>new Promise(r=>window.giveClip=r),writeText:async()=>{}}})}")
    ok('the log can be saved',g.evaluate("document.querySelector('[data-act=savelog]').getAttribute('aria-disabled')")=='false')
    g.evaluate("void sendMyClipboard()"); g.wait_for_timeout(100); g.evaluate("()=>{window.showSaveFilePicker=()=>new Promise(r=>window.givePick=()=>r({createWritable:async()=>({abort:async()=>{window.aborted=true},write(){},close(){}})}))}"); g.evaluate("void download('C:\\\\mom.txt','mom.txt',5)"); g.wait_for_timeout(100)
    g.evaluate("disconnect()"); g.wait_for_timeout(400); g.evaluate("startSession({id:'b2',name:'Dad PC'})"); until(g,"S.connected&&S.ctl?.readyState==='open'&&!!S.info",15000)
    ok('nothing of the first PC is left',g.evaluate("$('logOut').textContent===''&&$('clipIn').value===''&&!Term.id&&document.querySelector('[data-act=savelog]').getAttribute('aria-disabled')==='true'"))
    g.evaluate("()=>{rx.ctl.length=rx.file.length=0;giveClip('password of mom');givePick()}"); g.wait_for_timeout(400); r=g.evaluate("[rx.ctl.filter(m=>m.cmd==='clip'),rx.file,!!window.aborted]"); ok("a clipboard read for the first PC doesn't go to the second",r[0]==[],r); ok('nor does a download asked for there',not any('get' in m for m in r[1]) and r[2],r)
    # ---- two viewers with different wishes come to rest
    g.evaluate("()=>{rx.ctl.length=0;window.infoPatch={viewers:2,settings:{fps:30,kbps:8000,maxw:1280,maxh:720,monitor:0,audio:true}};S.awaitEcho=0;for(let i=0;i<6;i++)H.ctl.send(JSON.stringify(INFO()))}"); g.wait_for_timeout(600); n=g.evaluate("rx.ctl.filter(m=>m.cmd==='settings').length"); ok("somebody else's settings aren't fought over",n==0,n); g.evaluate("window.infoPatch={}")
    # ---- blocking is only said once the PC says so
    g.evaluate("()=>{$('toast').textContent='';disarm('block');toggleBlock();toggleBlock()}"); g.wait_for_timeout(150); ok('blocked isn\'t claimed before it is true',not g.evaluate("S.blocked")); g.evaluate("()=>{infoPatch={blocked:true};H.ctl.send(JSON.stringify(INFO()))}"); ok('   and shown when it is',until(g,"S.blocked&&/paused/.test(document.body.innerText)",3000)); g.evaluate("infoPatch={}")
    # ---- keys: what the toolbar shortcut opens can be used with Tab
    g.evaluate("MEDIA.focus()"); g.evaluate("()=>{bar.classList.add('tuck');rx.keys.length=0}"); g.keyboard.press('Control+Alt+Shift+M'); g.wait_for_timeout(150); ok('the toolbar shortcut puts the keyboard there',g.evaluate("bar.contains(document.activeElement)")); g.evaluate("rx.keys.length=0"); g.keyboard.press('Tab'); g.wait_for_timeout(150); ok('   Tab stays here',not any(m[0]==5 and m[2]==15 for m in g.evaluate("rx.keys")),g.evaluate("rx.keys")); g.evaluate("()=>{document.activeElement.blur();refocus()}")
    # ---- paste waits until the text is really there
    g.evaluate("()=>{infoPatch={};H.ctl.send(JSON.stringify(INFO()));S.hostClip='';rx.ctl.length=0;window.went=null;window.gen0=S.gen;pushClip('new text');clipThere('new text').then(()=>went='yes',()=>went='no')}"); g.wait_for_timeout(700); ok('a paste waits for their PC',g.evaluate("went")is None,g.evaluate("went")); g.evaluate("H.ctl.send(JSON.stringify({t:'clipset',ok:true}))"); ok('   and goes once it is there',until(g,"went==='yes'",2000)); g.evaluate("()=>{went=null;clipThere('x').then(()=>went='yes',()=>went='no');H.ctl.send(JSON.stringify({t:'clipset',ok:false}))}"); ok('   or not at all',until(g,"went==='no'",2000))
    # ---- recording: the person there is told first
    g.evaluate("()=>{const c=S.ctl;S.ctl=null;toggleRec();S.ctl=c}"); ok('no recording before they can be told',not g.evaluate("!!Rec.mr"))
    # ---- the person at the PC says stop, and the page never hears it
    g.evaluate("()=>{const f=api;window.asks=[];api=(p,b,s)=>{if(p==='/api/client/connect')asks.push(b.opts.again);return f(p,b,s)};S.upAt=now()-20000;killHost()}"); ok('coming back by itself says that nobody asked',until(g,"asks.length>0&&asks[0]===true",20000),g.evaluate("asks")); until(g,"S.connected",15000)
    g.evaluate("()=>{window.f2=api;api=async(p,b,s)=>{if(p==='/api/client/connect')return{sid:'s',sidTok:'t'};if(p==='/api/client/poll')return{msgs:[{data:{type:'error',final:true,msg:'They ended it.'}}]};return f2(p,b,s)};S.wasUp=true;void connect()}"); g.wait_for_timeout(2500); ok('a no from them is the last word until somebody taps',g.is_visible('#ovRetry') and 'They ended it.' in g.inner_text('#ovText') and not g.evaluate("S.retryT"),g.inner_text('#overlay')); g.evaluate("()=>{api=f2}")
    g.evaluate("()=>{asks.length=0;S.retries=0;$('ovRetry').click()}"); ok('tapping Retry is asking',until(g,"asks.length>0&&!asks[0]",5000),g.evaluate("asks")); until(g,"S.connected",15000)
    ok('no script errors',not errs(g),errs(g)); g.context.close()

    # ---- fingers
    if CDP:
        g=page(p,390,844,True); login(g); ok('phone session',session(g,'{"video":true}')); until(g,"mediaW()>0"); g.wait_for_timeout(300); g.evaluate("()=>{closeAllDialogs();closeBar()}"); c=g.context.new_cdp_session(g)
        def t(kind,*pts): c.send('Input.dispatchTouchEvent',{'type':kind,'touchPoints':[{'x':x,'y':y,'id':i} for i,(x,y) in enumerate(pts)]}); g.wait_for_timeout(25)
        def btn(): g.wait_for_timeout(150); r=g.evaluate("()=>{const r=rx.keys.concat();rx.keys.length=0;return r}"); return [m for m in r if m[0]==3]
        btn(); t('touchStart',(200,400)); t('touchCancel'); r=btn(); ok('a touch the phone takes away is no tap',r==[],r)
        t('touchStart',(150,400),(250,400)); t('touchCancel'); g.wait_for_timeout(400); r=btn(); ok('   nor a right click',r==[],r)
        t('touchStart',(200,400)); g.evaluate("window.dispatchEvent(new Event('blur'))"); g.wait_for_timeout(600); r=btn(); ok('leaving the page while holding presses nothing',r==[],r); t('touchEnd'); btn()
        g.evaluate("()=>{setRemote([13107,26214]);const d=S.inp;S.inp=null;window.__inp=d}"); t('touchStart',(200,400)); t('touchEnd'); r=[m for m in btn() if m[2]==1]; ok('a click says where, even when the move got lost',r and r[0][3]==1 and abs(r[0][4]+r[0][5]*256-13107)<700 and abs(r[0][6]+r[0][7]*256-26214)<700,r); g.evaluate("S.inp=__inp")
        g.evaluate("toggleKbd()"); g.wait_for_timeout(150); g.click('#xkeys [data-mod=ctrl]'); g.evaluate("kbd.blur()"); g.wait_for_timeout(100); g.evaluate("toggleKbd()"); g.wait_for_timeout(150); btn(); g.keyboard.insert_text('a'); g.wait_for_timeout(150); r=g.evaluate("rx.keys"); ok('Ctrl from before the keyboard was closed is forgotten',any(m[0]==6 for m in r) and not any(m[0]==5 for m in r),r)
        ok('no script errors on the phone',not errs(g),errs(g))
    done()
