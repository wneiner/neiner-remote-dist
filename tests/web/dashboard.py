# The list, sign-in, Manage and chat: failures, garbage replies, damaged storage.
from qa import *
seed.seed()
with sync_playwright() as p:
    g=page(p); ok('page starts under its real security policy',g.evaluate("typeof S==='object'")); login(g); g.wait_for_timeout(500); ok('no errors on the dashboard',not errs(g),errs(g))
    # C7 broken link
    x=page(p,url=U+'#host=%E0%A4%A'); x.wait_for_timeout(300); ok('C7 broken #host link still opens the page',x.is_visible('#login'),x.errs)
    # C18 corrupted storage
    for v in ['null','5','"x"','[1]','{"fps":"abc","res":null,"kbps":{}}','{bad']:
        x=page(p,init="try{localStorage.setItem('nr.v1.prefs',%s);localStorage.setItem('nr.v1.split','\"zz\"');localStorage.setItem('nr.v1.edge','null');localStorage.setItem('nr.v1.last','7')}catch{}"%json.dumps(v)); x.wait_for_timeout(200); o=x.is_visible('#login')
        if o: login(x); x.wait_for_timeout(200)
        ok('C18 starts with damaged saved settings '+v[:18],o and not errs(x) and x.evaluate("[...document.querySelectorAll('#defaultsBody select')].every(s=>s.selectedIndex>=0)"),(o,errs(x),x.evaluate("[...document.querySelectorAll('#defaultsBody select')].map(s=>s.selectedIndex)"))); x.context.close()
    # storage blocked / full
    x=page(p,init="Object.defineProperty(window,'localStorage',{get(){throw new DOMException('no','SecurityError')}})"); login(x); x.wait_for_timeout(300); ok('works with storage blocked',x.locator('.host').count()>2 and not errs(x),errs(x))
    x=page(p,init="Storage.prototype.setItem=()=>{throw new DOMException('full','QuotaExceededError')}"); login(x); x.wait_for_timeout(300); ok('works with storage full',x.locator('.host').count()>2 and not errs(x),errs(x))
    # C3 garbage replies (hotel Wi-Fi sign-in page)
    x=page(p); x.evaluate("()=>{window.fetch=async()=>new Response('<html>Wi-Fi sign in</html>',{headers:{'content-type':'text/html'}})}"); x.fill('#pw','pw'); x.keyboard.press('Enter'); x.wait_for_timeout(500)
    ok('C3 login answered by a web page: says so, stays on sign-in',x.is_visible('#login') and x.inner_text('#loginErr')!='',x.inner_text('body')[:120])
    x=page(p); login(x); x.route('**/api/hosts',lambda r:r.fulfill(status=200,content_type='text/html',body='<html>Wi-Fi sign in</html>')); x.evaluate("void loadHosts()"); x.wait_for_timeout(400)
    ok('C3 list answered by a web page: not "No PCs yet"','No PCs yet' not in x.inner_text('#hostlist'),x.inner_text('#hostlist')[:100])
    # C5 one failed poll
    for how in ['abort','500','html500']:
        x=page(p); login(x); n=x.locator('.host').count()
        x.route('**/api/hosts',(lambda h:(lambda r:r.abort() if h=='abort' else r.fulfill(status=500,body='{"error":"x"}' if h=='500' else '<h1>oops</h1>')))(how)); x.evaluate("void loadHosts()"); x.wait_for_timeout(500)
        ok(f'C5 list stays when one refresh fails ({how})',x.locator('.host').count()==n,x.inner_text('#hostlist')[:80]); x.context.close()
    # C4 a refresh that never answers
    x=page(p); login(x); x.evaluate("()=>{window.__n=0;const f=window.fetch;window.fetch=(u,o)=>/api.hosts$/.test(u)?(__n++,new Promise((_,no)=>o.signal.addEventListener('abort',()=>no(new DOMException('x','AbortError'))))):f(u,o)}"); x.evaluate("API_WAIT&&0") if x.evaluate("typeof API_WAIT!=='undefined'") else None; x.evaluate("void loadHosts()"); x.wait_for_timeout(28000); n=x.evaluate("performance.getEntriesByType('resource').filter(r=>/api.ice$/.test(r.name)).length"); ok('the ways to reach a PC are asked for once, not with every refresh',n==1,n); ok('C4 keeps refreshing after one that never answers',x.evaluate('__n')>1,x.evaluate('__n')); x.context.close()
    # C6 click during a refresh
    m=g.locator('.host.on button[aria-label^="Manage"]').first; bb=m.bounding_box(); g.mouse.move(bb['x']+10,bb['y']+10); g.mouse.down(); g.evaluate("void loadHosts()"); g.wait_for_timeout(400); g.mouse.up(); g.wait_for_timeout(300)
    ok('C6 a click during a refresh counts',g.evaluate("!!$('mgDlg')?.open")); 
    if not g.evaluate("!!$('mgDlg')?.open"): m.click()
    # C1 long PowerShell
    cmd="Get-ChildItem 'C:\\Program Files' -Recurse -Filter *.log | Where-Object Length -gt 10MB | Remove-Item -WhatIf -Verbose"
    g.click('#mgDlg >> text=Run PowerShell'); g.wait_for_timeout(200); g.keyboard.insert_text(cmd); g.click('#txtOk'); g.wait_for_timeout(500)
    got=seed.sql("SELECT arg FROM cmds WHERE cmd='run' ORDER BY id DESC LIMIT 1"); ok('C1 a long command arrives whole',got and got[0]['arg']==cmd,got)
    # C9 reading a long result
    i=seed.sql("SELECT id,host FROM cmds WHERE cmd='run' ORDER BY id DESC LIMIT 1")[0]; seed.sql("UPDATE cmds SET status='done',result='%s' WHERE id=%d RETURNING id"%('\n'.join('line %d'%k for k in range(400)),i['id'])); g.wait_for_timeout(3000)
    g.evaluate("()=>{const d=document.querySelector('#mgDlg details');d.open=true;d.querySelector('pre').scrollTop=900}"); g.wait_for_timeout(5500); ok('C9 a long result keeps its place while you read',g.evaluate("document.querySelector('#mgDlg details pre').scrollTop")==900,g.evaluate("document.querySelector('#mgDlg details pre').scrollTop"))
    # C17 Escape in a question
    g.evaluate("()=>{window.__r='?';askText({title:'t',label:'l'}).then(v=>window.__r=v)}"); g.wait_for_timeout(200); g.keyboard.press('Escape'); g.wait_for_timeout(200); ok('C17 Escape answers the question with "no"',g.evaluate("window.__r")is None,g.evaluate("window.__r"))
    g.evaluate("closeAllDialogs()")
    # one question right after another: the first one's late "closed" must not answer the second
    r=g.evaluate("""async()=>{const out=[];const A=ask({msg:'one'});$('ask').close();const B=ask({msg:'two'});out.push(await A);await sleep(100);out.push($('ask').open);let b='waiting';B.then(v=>b=v);await sleep(50);out.push(b);$('askYes').click();await sleep(50);out.push(b);
      const C=ask({msg:'three'});$('askYes').click();const D=ask({msg:'four'});out.push(await C);await sleep(100);out.push($('ask').open);$('askNo').click();out.push(await D);
      const E=askText({title:'five'});$('txtDlg').close();const F=askText({title:'six'});await sleep(100);out.push($('txtDlg').open);$('txtInput').value='yes';$('txtOk').click();out.push(await F);return out}""")
    ok('questions in quick succession keep their own answers',r==[False,True,'waiting',True,True,True,False,True,'yes'],r)
    # C10 chat whose first load fails
    g.route('**/api/hosts/chat',lambda r:r.abort()); g.locator('.host.on button[aria-label^="Chat"]').first.click(); g.wait_for_timeout(500); g.unroute('**/api/hosts/chat'); g.wait_for_timeout(4800); ok('C10 chat recovers after a failed first load','Loading' not in g.inner_text('#chatBody'),g.inner_text('#chatBody'))
    g.evaluate("closeAllDialogs()")
    # C22 pictures after sign-out
    g.evaluate("()=>{Peeks.set('a1',{src:'data:image/jpeg;base64,AAAA',at:Date.now()});renderHosts(allHosts)}"); g.evaluate("$('logout').click()"); g.wait_for_timeout(200); ok('C22 sign out forgets screens and the list',g.evaluate("Peeks.size===0&&!document.querySelector('.host')"))
    ok('no errors at the end',not errs(g),errs(g))
    # names
    for i in ['gen','mgDlg']: pass
    done()
