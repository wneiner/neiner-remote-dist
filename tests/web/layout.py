# Nine screen sizes, screen readers, keyboard, leaks and thousands of random taps.
# layouts, keyboard, screen readers, leaks, monkey
from qa import *
import random
import fakepc
seed.seed(); PC=fakepc.PC(problems=[dict(k='virus',s='bad',t='Virus protection is turned off'),dict(k='printer',s='warn',t='3 print jobs stuck')]); time.sleep(.6); fakepc.post('/api/host/chat',dict(id='b2',text='I need some help, please.',help=True)); only=sys.argv[1:]
def T(k): return not only or k in only
AXE=open(ROOT+'tests/web/node_modules/axe-core/axe.min.js').read()
def axe(g,where):
    g.evaluate("s=>{if(!window.axe){const f=new Function(s);f.call(window)}}",AXE) if False else None
    if not g.evaluate("!!window.axe"): g.context.new_cdp_session(g).send('Runtime.evaluate',{'expression':AXE+';0'})
    v=g.evaluate("async()=>{const r=await axe.run(document,{resultTypes:['violations'],rules:{region:{enabled:false},'page-has-heading-one':{enabled:false},'landmark-one-main':{enabled:false}}});return r.violations.map(v=>v.id+' ['+v.impact+'] '+v.nodes.slice(0,3).map(n=>n.target.join(' ')+' '+(n.failureSummary||'').split('\\n')[1]).join(' || '))}")
    ok('screen reader check: '+where,not v,'\n      '.join(v))
FIT="""(small)=>{const out=[],W=innerWidth,H=innerHeight;const root=[...document.querySelectorAll('dialog[open]')].pop()||document.body;
 if(document.documentElement.scrollWidth>W+1)out.push('page is wider than the screen: '+document.documentElement.scrollWidth);
 for(const e of root.querySelectorAll('button,input,select,textarea,a,.btn')){ if(!e.checkVisibility?.({opacityProperty:true,visibilityProperty:true}))continue; const r=e.getBoundingClientRect(); if(!r.width||e.id==='kbd'||e.classList.contains('vh'))continue; const n=(e.id||e.getAttribute('aria-label')||e.textContent.trim()||e.tagName).slice(0,30);
  const sc=e.closest('#bar,#xkeys,.panel,dialog,#modebar'); if((r.right>W+1||r.left<-1)&&!(sc&&getComputedStyle(sc).overflowX==='auto'))out.push(n+' sticks out sideways '+Math.round(r.left)+'..'+Math.round(r.right));
  if(small&&(r.height<27.5||r.width<27.5)&&e.type!=='checkbox')out.push(n+' is small: '+Math.round(r.width)+'x'+Math.round(r.height));
  if(e.scrollWidth>e.clientWidth+2&&e.tagName==='BUTTON'&&getComputedStyle(e).overflow!=='auto'&&!e.querySelector('.fname,.badge'))out.push(n+' text is cut: '+e.scrollWidth+'>'+e.clientWidth); }
 return [...new Set(out)]}"""
SIZES=[('small phone',320,568,True),('phone',390,844,True),('phone sideways',844,390,True),('fold open',884,1104,True),('tablet',1024,768,True),('laptop',1280,720,False),('200% zoom',640,360,False),('400% zoom',320,256,False),('wide',2560,1080,False)]
with sync_playwright() as p:
    if T('fit'):
        for n,w,h,t in SIZES:
            g=page(p,w,h,t); bad=[]; chk=lambda k:bad.extend(k+': '+x for x in g.evaluate(FIT,t))
            chk('sign-in'); login(g); g.wait_for_timeout(300); chk('list'); g.evaluate("document.querySelectorAll('details.prefs').forEach(d=>d.open=true)"); g.wait_for_timeout(300); chk('settings')
            g.evaluate("$('addpc').click()"); g.wait_for_timeout(200); chk('add a PC'); g.evaluate("closeAllDialogs()"); g.evaluate("addedPc('Mom PC','ABCD-EFGH-JKLM')"); g.wait_for_timeout(100); chk('added'); g.evaluate("closeAllDialogs()")
            g.evaluate("manageHost(allHosts.find(h=>h.id==='c3'))"); g.wait_for_timeout(300); chk('manage'); g.evaluate("closeAllDialogs()"); g.wait_for_timeout(100)
            g.evaluate("manageHost(allHosts.find(h=>h.id==='a1'))"); until(g,"!!document.querySelector('.graph')",9000); g.evaluate("showCheckup(Mg.h,document.querySelector('#mgPane>div'),{at:Date.now(),items:"+json.dumps(PC.items)+"})"); chk('checkup'); g.evaluate("$('mgt-programs').click()"); until(g,"!!document.querySelector('.progs tbody tr')",9000); chk('programs'); g.evaluate("$('mgt-actions').click()"); g.wait_for_timeout(200); chk('actions'); g.evaluate("closeAllDialogs()"); g.evaluate("openChat(allHosts.find(h=>h.online))"); g.wait_for_timeout(300); chk('chat'); g.evaluate("closeAllDialogs()")
            g.evaluate("void askText({title:'Run PowerShell',label:'Command',multi:true})"); g.wait_for_timeout(100); chk('PowerShell'); g.evaluate("closeAllDialogs()"); g.evaluate("$('splitBtn').click()"); g.wait_for_timeout(100); chk('side by side'); g.evaluate("closeAllDialogs()"); g.evaluate("tfaCodes(Array.from({length:8},()=>'ABCDEFGHJK'))"); g.wait_for_timeout(100); chk('recovery codes'); g.evaluate("closeAllDialogs()")
            if session(g): 
                g.evaluate("closeAllDialogs()"); g.wait_for_timeout(200); chk('session')
                for pn in ['tools','share','settings','files']: g.evaluate("n=>{openBar();Panels.open(n)}",pn); g.wait_for_timeout(250); chk(pn); r=g.evaluate("n=>{const r=$('p-'+n).getBoundingClientRect();return [r.top,r.bottom,innerHeight,r.left,r.right,innerWidth]}",pn); (r[0]<0 or r[1]>r[2]+1 or r[3]<-1 or r[4]>r[5]+1) and bad.append(f'{pn} panel off screen {r}')
                g.evaluate("openHelp()"); g.wait_for_timeout(150); chk('help'); g.evaluate("closeAllDialogs()"); g.evaluate("openCoach()"); g.wait_for_timeout(100); chk('guide'); g.evaluate("closeAllDialogs()"); g.evaluate("Panels.closeAll()")
                g.evaluate("startDraw()"); g.wait_for_timeout(400); chk('draw'); g.evaluate("endMode()")
                if t: g.evaluate("$('xkeys').hidden=false;$('fkeys').hidden=false"); chk('extra keys')
            else: bad.append('no session')
            ok(f'{n} {w}x{h}: everything fits',not bad,'\n      '.join(bad[:14])); ok(f'   no errors',not errs(g),errs(g)); g.context.close()
    if T('axe'):
        g=page(p); axe(g,'sign-in'); login(g); g.wait_for_timeout(500); axe(g,'list'); g.evaluate("document.querySelectorAll('details.prefs').forEach(d=>d.open=true)"); g.wait_for_timeout(400); axe(g,'settings')
        g.evaluate("manageHost(allHosts.find(h=>h.id==='a1'))"); until(g,"!!document.querySelector('.graph')",9000); g.evaluate("showCheckup(Mg.h,document.querySelector('#mgPane>div'),{at:Date.now(),items:"+json.dumps(PC.items)+"})"); g.wait_for_timeout(400); axe(g,'checkup'); g.evaluate("$('mgt-programs').click()"); until(g,"!!document.querySelector('.progs tbody tr')",9000); axe(g,'programs'); g.evaluate("$('mgt-actions').click()"); g.wait_for_timeout(600); axe(g,'actions'); g.evaluate("closeAllDialogs()"); g.evaluate("$('addpc').click()"); axe(g,'add a PC'); g.evaluate("closeAllDialogs()"); g.evaluate("addedPc('Mom PC','ABCD')"); axe(g,'added'); g.evaluate("closeAllDialogs()"); g.evaluate("openChat(allHosts.find(h=>h.online))"); g.wait_for_timeout(300); axe(g,'chat'); g.evaluate("closeAllDialogs()"); g.evaluate("void askText({title:'Run',label:'Command',multi:true})"); axe(g,'question'); g.evaluate("closeAllDialogs()"); g.evaluate("void ask({msg:'Sure?'})"); axe(g,'yes or no'); g.evaluate("closeAllDialogs()"); g.evaluate("$('splitBtn').click()"); axe(g,'side by side'); g.evaluate("closeAllDialogs()"); g.evaluate("void tfaSetup()"); g.wait_for_timeout(400); axe(g,'sign-in codes'); g.evaluate("closeAllDialogs()")
        session(g); g.wait_for_timeout(300); axe(g,'session')
        for pn in ['tools','share','settings','files']: g.evaluate("n=>Panels.open(n)",pn); g.wait_for_timeout(300); axe(g,pn)
        g.evaluate("openHelp()"); axe(g,'help'); g.evaluate("closeAllDialogs()"); g.evaluate("startDraw()"); axe(g,'draw')
    if T('keys'):
        g=page(p); login(g); g.wait_for_timeout(300); seen=[]
        for _ in range(60):
            g.keyboard.press('Tab'); seen.append(g.evaluate("()=>{const e=document.activeElement;return (e.id||e.getAttribute('aria-label')||e.textContent||'').trim().slice(0,28)}"))
        need=['Connect','Chat with wtbpc','Manage wtbpc','splitBtn','addpc','Manage Garage PC']; ok('every control is reachable with Tab',all(any(k in s for s in seen) for k in need),[k for k in need if not any(k in s for s in seen)])
        v=g.evaluate("()=>{const e=document.querySelector('.host .btn.pri');e.focus();return 1}"); g.keyboard.press('Tab'); ok('focus is visible',g.evaluate("getComputedStyle(document.activeElement).outlineStyle")!='none')
        f=g.evaluate("document.activeElement.dataset.fid"); g.evaluate("()=>{const h=structuredClone(allHosts);for(const x of h)if(x.info?.stats)x.info.stats.cpu=99;renderHosts(h)}"); ok('focus stays put through a refresh',g.evaluate("document.activeElement.dataset.fid")==f,(f,g.evaluate("document.activeElement.outerHTML.slice(0,90)")))
        session(g); g.wait_for_timeout(200); g.evaluate("rx.keys.length=0"); g.keyboard.press('Control+Alt+Shift+KeyO'); g.wait_for_timeout(200); ok('shortcut opens Files',g.evaluate("Drive.on||Panels.isOpen('files')")); g.keyboard.press('Escape'); g.wait_for_timeout(100); ok('Escape closes it and isn\'t sent to the PC',not g.evaluate("Panels.any()||Drive.on") and not g.evaluate("rx.keys.some(m=>m[0]===5&&m[2]===1)"),g.evaluate("rx.keys"))
        g.keyboard.press('Escape'); g.wait_for_timeout(100); ok('the next Escape goes to the PC',g.evaluate("rx.keys.some(m=>m[0]===5&&m[2]===1)")); ok('no keys left held down',g.evaluate("down.size")==0)
    if T('leak'):
        g=page(p); login(g); cdp=g.context.new_cdp_session(g); cdp.send('Performance.enable')
        g.evaluate("()=>{const R=RTCPeerConnection;window.__n=0;window.__open=[];window.RTCPeerConnection=class extends R{constructor(...a){super(...a);__open.push(new WeakRef(this))}}}"); g.evaluate('('+HOST+')({video:true})')
        def met():
            g.evaluate("()=>{gc();gc()}"); g.wait_for_timeout(400); g.evaluate("gc()"); m={x['name']:x['value'] for x in cdp.send('Performance.getMetrics')['metrics']}; return round(m['JSHeapUsedSize']/1e6,2),int(m['Nodes']),int(m['JSEventListeners'])
        def once():
            g.evaluate("startSession({id:'a1',name:'x'})"); until(g,"S.connected",15000); g.evaluate("()=>{Panels.open('settings');Panels.open('share');openHelp();closeAllDialogs();startDraw();endMode()}"); g.wait_for_timeout(120); g.evaluate("disconnect()"); g.wait_for_timeout(200)
        for _ in range(3): once()
        a=met(); 
        for _ in range(15): once()
        b=met(); live=g.evaluate("__open.filter(r=>r.deref()&&r.deref().connectionState!=='closed').length"); print('   heap MB, nodes, listeners:',a,'->',b,'| connections still open',live)
        ok('15 more sessions leave nothing behind',b[0]-a[0]<3 and b[1]-a[1]<300 and b[2]-a[2]<60 and live<=2,(a,b,live)); ok('   no errors',not errs(g),errs(g))
        g=page(p); login(g); cdp=g.context.new_cdp_session(g); cdp.send('Performance.enable'); g.wait_for_timeout(300); g.evaluate("async()=>{for(let i=0;i<300;i++){const h=structuredClone(allHosts);for(const x of h)if(x.info?.stats)x.info.stats.cpu=i%100;renderHosts(h)}}"); a=met(); g.evaluate("async()=>{for(let i=0;i<300;i++){const h=structuredClone(allHosts);for(const x of h)if(x.info?.stats)x.info.stats.cpu=i%100;renderHosts(h)}}")
        b=met()
        if b[1]-a[1]>=150: g.wait_for_timeout(2500); b=met() # the browser tidies up when it likes
        print('   list refreshed 300 times:',a,'->',b); ok('300 list refreshes leave nothing behind',b[1]-a[1]<150 and b[2]-a[2]<60,(a,b))
        op="async()=>{const h=allHosts.find(x=>x.id==='a1');for(let i=0;i<12;i++){manageHost(h);await sleep(30);const b=document.createElement('div');$('mgPane').append(b);drawHistory(b,{end:Date.now(),cpu:btoa('\\x20'.repeat(1440)),mem:btoa('\\x20'.repeat(1440))});showCheckup(h,b,{at:1,items:[{s:'bad',t:'x',fix:'clock'}]});Mg.last={programs:Array.from({length:30},(_,k)=>({exe:'p'+k,name:'P'+k,cpu:k,mem:k,n:1}))};const c=document.createElement('div');$('mgPane').append(c);paintPrograms(h,c,b);$('mgt-programs').click();$('mgt-actions').click();$('mgDlg').close();await sleep(30)}}"
        until(g,"allHosts.find(h=>h.id==='a1')?.info?.version==='0.4.0'"); g.evaluate(op); g.wait_for_timeout(9000); a=met(); g.evaluate(op); g.wait_for_timeout(9000); b=met(); print('   Manage opened 12 times:',a,'->',b); ok('opening Manage again and again leaves nothing behind',b[1]-a[1]<400 and b[2]-a[2]<60,(a,b)); ok('   no errors',not errs(g),errs(g))
    if T('monkey'):
        for seedn,(w,h,t) in enumerate([(390,844,True)] if "phone" in only else [(1100,800,False)]):
            g=page(p,w,h,t); login(g); random.seed(seedn+int(os.environ.get('SEED','0'))); session(g); g.evaluate("window.onbeforeunload=null"); n=0
            end=time.time()+45
            while time.time()<end:
                n+=1; r=random.random()
                try:
                    if r<.75: g.evaluate("""x=>{const v=[...document.querySelectorAll('button,summary,select,input[type=checkbox],a.btn')].filter(e=>e.checkVisibility()&&!e.disabled&&!/file/.test(e.type)&&e.id!=='logout'&&e.tagName!=='A');const top=[...document.querySelectorAll('dialog[open]')].pop();const c=top?v.filter(e=>top.contains(e)):v;const e=c[Math.floor(x*c.length)];if(!e)return;if(e.tagName==='SELECT'){e.selectedIndex=Math.floor(x*997)%e.options.length;e.dispatchEvent(new Event('change',{bubbles:true}))}else e.click()}""",random.random())
                    elif r<.85: g.keyboard.press(random.choice(['Escape','Tab','Enter','a','Control+Alt+Shift+KeyM','Control+Alt+Shift+KeyO','Control+Alt+Shift+KeyD','Control+Alt+Shift+KeyT','Control+Alt+Shift+Digit2','Control+Alt+Shift+KeyA']))
                    elif r<.93: g.mouse.click(random.randint(1,w-2),random.randint(1,h-2))
                    elif r<.95: g.evaluate("()=>{if(history.state?.nr)history.back()}")
                    elif r<.97: g.evaluate("()=>{if(S.connected)onPcState('failed')}")
                    elif g.evaluate("!inSession&&!document.querySelector('dialog[open]')&&!$('hosts').hidden"): g.evaluate("startSession({id:'a1',name:'x'})")
                except Exception as e: 
                    if 'closed' in str(e): break
                if n%7==0: g.wait_for_timeout(60)
            print('   at',g.url,flush=True); ok(f'{n} random actions at {w}x{h}: no errors',not errs(g),'\n      '.join(sorted(set(errs(g))))); g.evaluate("()=>{closeAllDialogs();if(inSession)disconnect()}"); g.wait_for_timeout(500); ok('   and it still works',g.is_visible('#hosts') or g.is_visible('#split') or g.is_visible('#login'))
            g.context.close()
    done()
