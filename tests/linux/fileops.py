# What the file browser has the PC do by itself: copy, move, zip, unzip, measure, save a changed text. And the views. Run like files.py.
import sys,os,subprocess,tempfile,json,time,zipfile,shutil,pwd,filecmp; sys.path.insert(0,os.path.join(os.path.dirname(os.path.abspath(__file__)),'../web'))
from qa import *
import urllib.request as u
BIN=os.environ['NR_BIN']; USER=os.environ.get('NR_USER','tester'); D=tempfile.mkdtemp(prefix='nr-'); os.chmod(D,0o755); TOUCH='touch' in sys.argv; SHOTS=os.environ.get('SHOTS')
_until=until
def until(g,js,s=8): return _until(g,js,int(s*1000))
def wait(f,s=10):
    t=time.time()
    while time.time()-t<s:
        try:
            if f(): return True
        except Exception: pass
        time.sleep(.1)
    return False
home=pwd.getpwnam(USER).pw_dir; uid=pwd.getpwnam(USER).pw_uid; W=home+'/qa ops'; T=home+'/.local/share/Trash'; shutil.rmtree(W,ignore_errors=True); shutil.rmtree(T,ignore_errors=True)
def put(p,b=b'x'):
    os.makedirs(os.path.dirname(W+'/'+p),exist_ok=True); open(W+'/'+p,'wb').write(b)
rd=lambda p: open(W+'/'+p,'rb').read(); here=lambda p: os.path.lexists(W+'/'+p)
put('tree/a.txt',b'a'*3000); put('tree/sub/b.bin',os.urandom(200000)); put('tree/sub/deep/c.txt',b'c'); os.makedirs(W+'/tree/void'); os.symlink('a.txt',W+'/tree/link'); os.chmod(W+'/tree/a.txt',0o750); os.utime(W+'/tree/a.txt',(1e9,1e9))
put('to/a.txt',b'old a'); put('a.txt',b'new a'); put('B.log',b'l'*5000); put('c.exe',b'e'*900000); put('big.dat',os.urandom(1<<20)*300); os.makedirs(W+'/empty'); put('text.ini',b'\xef\xbb\xbfone\r\ntwo\r\n'); put('plain.txt','Größe\nzwei\n'.encode()); put('old.txt','Größe'.encode('cp1252')); put('secret/x.txt')
with zipfile.ZipFile(W+'/good.zip','w',zipfile.ZIP_DEFLATED) as z: z.writestr('top.txt','top'); z.writestr('in/ner.txt','n'*9000); z.writestr('void/','')
with zipfile.ZipFile(W+'/evil.zip','w') as z:
    for n in ('../out.txt','/abs.txt','a/../../out2.txt','fine.txt'): z.writestr(n,'evil')
    i=zipfile.ZipInfo('ln'); i.external_attr=0o120777<<16; z.writestr(i,'/etc/passwd')
b=bytearray(rd('good.zip')); b[6]|=1; k=b.find(b'PK\1\2'); b[k+8]|=1; put('pass.zip',bytes(b)); put('broken.zip',b'PK nonsense')
b=bytearray(rd('good.zip')); k=b.find(b'PK\1\2'); b[14]^=255; b[k+16]^=255; put('crc.zip',bytes(b))
for i in range(5): put(f'many/f{i}.txt',b'%d'%i*(i+1))
subprocess.run(['chown','-hR',f'{uid}:{uid}',W]); os.chown(W+'/secret',0,0); os.chmod(W+'/secret',0o700)
NAME='box '+os.urandom(3).hex(); seed.seed(); proc=None
def shot(g,n):
    if SHOTS: g.wait_for_timeout(250); g.screenshot(path=f'{SHOTS}/{n}.png')
with sync_playwright() as p:
    g=page(p,*((412,860) if TOUCH else (1200,860)),touch=TOUCH,accept_downloads=True); login(g)
    code=g.evaluate("async()=>(await api('/api/installer/link',{name:'"+NAME+"'})).linux").split('/l/')[1].split(' ')[0]; ident='0f0f0f0f-aaaa-bbbb-cccc-'+os.urandom(6).hex()
    k=json.load(u.urlopen(u.Request('http://localhost:8790/api/enroll',json.dumps(dict(code=code,id=ident)).encode(),{'content-type':'application/json'})))
    json.dump(dict(server='http://localhost:8791',key=k['key'],name=k['name'],id=ident,user=USER),open(D+'/config.json','w')); proc=subprocess.Popen([BIN,'agent'],env={**os.environ,'NR_DATA':D},stderr=open(D+'/err','a'))
    H=f"allHosts.find(h=>h.id==='{ident}')"; ok('the PC is there',until(g,f"(loadHosts(),{H}?.online)",20))
    g.click('.host:has-text("'+NAME+'") [aria-label^="Files on"]'); ok('files open',until(g,"Drive.on&&document.querySelectorAll('.dplace').length>0",15)); ok('   and the PC can do the new things',g.evaluate("Drive.can()"),g.evaluate("Drive.h"))
    def go(d=''): g.evaluate("d=>{Drive.pickNone();Drive.go(d)}",W+d); until(g,f"Drive.path==={json.dumps(W+d)}&&!document.querySelector('#dmain .dhint .spin')"); g.wait_for_timeout(250)
    names=lambda: g.evaluate("[...$('dmain').querySelectorAll('.drow')].map(r=>r.entry.n)")
    def row(n): return g.locator('#dmain .drow').filter(has=g.locator('.dn',has_text=n)).first
    def pick(*n): g.evaluate("n=>{Drive.pickNone();for(const r of $('dmain').querySelectorAll('.drow'))if(n.includes(r.entry.n))Drive.toggle(r)}",list(n))
    idle=lambda s=20: until(g,"!DX.busyAny()",s)
    last=lambda: g.evaluate("(t=>t&&[t.st,t.err,t.n])(DX.all.at(-1))")
    # views
    g.evaluate("Store.set('dview','det')"); go(); ok('details, in columns',g.evaluate("document.querySelectorAll('.dhead2 [data-by]').length===4&&Drive.was==='det'"),names()); n=names(); ok('   folders first',n[:3]==['empty','many','secret'],n); shot(g,'ops-details')
    if not TOUCH:
        g.click('.dhead2 [data-by=s]'); n=names(); fs=[x for x in n if os.path.isfile(W+'/'+x)]; ok('   a tap on Size puts the biggest first',fs[0]=='big.dat' and n[0] in('empty','many','secret','to','tree'),n); g.click('.dhead2 [data-by=s]'); n=names(); ok('   another one the smallest',n[-1]=='big.dat',n)
        g.click('.dhead2 [data-by=t]'); n=names(); ok('   by type',abs(n.index('a.txt')-n.index('plain.txt'))<=2,n); g.click('.dhead2 [data-by=m]'); g.click('.dhead2 [data-by=n]'); ok('   and by name again',names()[:2]==['empty','many'],names())
        row('a.txt').click(modifiers=['Control']); row('c.exe').click(modifiers=['Shift']); ok('Shift picks everything between',g.evaluate("Drive.pick.size")==g.evaluate("(a=>a('c.exe')-a('a.txt')+1)(n=>Drive.shown.findIndex(e=>e.n===n))"),g.evaluate("Drive.pick.size")); shot(g,'ops-picked')
        g.keyboard.press('Control+a'); ok('Ctrl+A picks all',g.evaluate("Drive.pick.size===Drive.shown.length")); g.keyboard.press('Escape'); ok('   Escape none, and the files stay open',until(g,"!Drive.pick.size&&Drive.on"))
        row('many').focus(); g.keyboard.type('pla'); ok('typing a name goes there',g.evaluate("document.activeElement.entry?.n==='plain.txt'"),g.evaluate("document.activeElement.entry?.n"))
        row('tree').click(button='right'); ok('a right click has a menu',g.is_visible('#dmenu') and 'Details' in g.inner_text('#dmenu') and 'Unpack' not in g.inner_text('#dmenu'),g.inner_text('#dmenu')); shot(g,'ops-menu'); g.click('#dmenu button:has-text("Details")')
    else: pick('tree'); g.click('#dsel [aria-label=More]'); shot(g,'ops-menu'); g.click('#dmenu button:has-text("Details")')
    ok('details of a folder',until(g,"/4 files, 3 folders/.test($('gen').innerText)"),g.inner_text('#gen')); shot(g,'ops-info'); g.click('#gen button:has-text("Done")')
    g.evaluate("Store.set('ddu',true)"); go(); ok('folders have a size when wanted',until(g,"Drive.rowOf(Drive.shown.find(e=>e.n==='tree'))?.innerText.includes('198')"),g.evaluate("Drive.rowOf(Drive.shown.find(e=>e.n==='tree'))?.innerText")); g.evaluate("Store.set('ddu',false)")
    # copy
    pick('tree'); g.evaluate("Drive.take('copy')"); go('/empty'); ok('what was copied waits at the bottom',g.is_visible('#dclip') and 'tree' in g.inner_text('#dclip')); shot(g,'ops-clip'); g.click('#dclip button:has-text("Copy here")'); idle()
    c=filecmp.dircmp(W+'/tree',W+'/empty/tree'); ok('a whole folder is copied',here('empty/tree/sub/deep/c.txt') and rd('empty/tree/sub/b.bin')==rd('tree/sub/b.bin') and here('empty/tree/void') and not c.left_only,last()); s=os.lstat(W+'/empty/tree/a.txt'); ok('   with date, rights, owner and links',s.st_mtime==1e9 and s.st_mode&0o777==0o750 and s.st_uid==uid and os.path.islink(W+'/empty/tree/link'),(s.st_mtime,oct(s.st_mode),s.st_uid))
    ok('   and the list shows it',until(g,"Drive.shown.some(e=>e.n==='tree')"))
    go(); pick('a.txt'); g.evaluate("Drive.take('copy')"); go('/to'); g.click('#dclip .pri'); ok('a name that is taken is asked about',until(g,"$('gen').open&&/already/.test($('gen').innerText)")); shot(g,'ops-clash'); g.click('#gen button:has-text("Keep both")'); idle(); ok('   both',wait(lambda:rd('to/a (1).txt')==b'new a') and rd('to/a.txt')==b'old a',os.listdir(W+'/to'))
    g.evaluate("void Drive.paste()"); until(g,"$('gen').open"); g.click('#gen button:has-text("Leave those out")'); idle(); ok('   left out',rd('to/a.txt')==b'old a' and len(os.listdir(W+'/to'))==2,last())
    g.evaluate("void Drive.paste()"); until(g,"$('gen').open"); g.click('#gen button:has-text("Cancel")'); g.wait_for_timeout(300); ok('   nothing at all',rd('to/a.txt')==b'old a')
    g.evaluate("void Drive.paste()"); until(g,"$('gen').open"); g.click('#gen button:has-text("Replace")'); ok('   replaced, the old one is in the trash',wait(lambda:rd('to/a.txt')==b'new a') and open(T+'/files/a.txt').read()=='old a',last())
    go(); pick('a.txt'); g.evaluate("Drive.take('copy')"); g.click('#dclip .pri'); ok('a copy beside it gets a number',wait(lambda:rd('a (1).txt')==b'new a'),last()); idle()
    job=lambda op,**a: g.evaluate("([op,a])=>Drive.link.ask(op,a,{until:m=>m.ok||m.clash}).then(m=>JSON.stringify(m),e=>e.message)",[op,a])
    r=job('copy',paths=[W+'/tree'],dir=W+'/tree/sub',how='both'); ok('not into itself','itself' in r,r); os.symlink(W+'/tree/sub',W+'/round'); r=job('copy',paths=[W+'/tree'],dir=W+'/round',how='both'); ok('   not over a link either','itself' in r,r); r=job('move',paths=[W+'/tree'],dir=W+'/tree',how='both'); ok('   nor moved','itself' in r,r)
    r=job('copy',paths=[W+'/a.txt'],dir=W+'/to'); ok('the PC asks by itself when nobody said how','clash' in r,r); r=job('copy',paths=['/'],dir=W+'/to',how='both'); ok('no whole drive','whole drive' in r,r)
    r=job('copy',paths=[W+'/secret',W+'/B.log'],dir=W+'/to',how='skip'); ok('what may not be read is said, the rest is copied','"skipped":1' in r and here('to/B.log'),r); r=job('copy',paths=[W+'/B.log'],dir='/root',how='both'); ok('   nor written where that person may not','"ok"' not in r or '"skipped":1' in r,r); ok('   really not',not os.path.exists('/root/B.log'))
    # folders together, stop
    put('mix/tree/a.txt',b'mine'); put('mix/tree/extra.txt'); subprocess.run(['chown','-hR',f'{uid}:{uid}',W+'/mix']); r=job('copy',paths=[W+'/tree'],dir=W+'/mix',how='skip'); ok('folders with the same name go together',rd('mix/tree/a.txt')==b'mine' and here('mix/tree/extra.txt') and here('mix/tree/sub/b.bin'),r)
    go(); pick('big.dat'); g.evaluate("Drive.take('copy')"); go('/empty'); g.evaluate("void Drive.paste()"); until(g,"DX.all.at(-1)?.got>0",5); shot(g,'ops-running'); g.evaluate("(t=>DX.stop?DX.stop(t):t.ctl.abort())(DX.all.at(-1))"); g.wait_for_timeout(700); ok('a stopped copy leaves nothing half behind',not here('empty/big.dat') or os.path.getsize(W+'/empty/big.dat')==300<<20,os.listdir(W+'/empty')); idle()
    # move
    go('/empty'); pick('tree'); g.evaluate("Drive.take('move')"); ok('moving says where to go first',g.evaluate("/open the folder/.test($('dclip').innerText)&&!$('dclip').querySelector('.pri')")); go('/many'); g.click('#dclip button:has-text("Move here")'); ok('a folder is moved',wait(lambda:here('many/tree/sub/deep/c.txt') and not here('empty/tree')),last()); idle(); ok('   and nothing waits any more',not g.is_visible('#dclip'))
    if os.stat('/dev/shm').st_dev!=os.stat(W).st_dev:
        X='/dev/shm/nr qa'; shutil.rmtree(X,ignore_errors=True); os.makedirs(X); os.chown(X,uid,uid); r=job('move',paths=[W+'/many/tree'],dir=X,how='both'); ok('to another drive too',os.path.exists(X+'/tree/sub/deep/c.txt') and os.path.islink(X+'/tree/link') and not here('many/tree'),r); shutil.rmtree(X)
    # zip
    go(); pick('tree','B.log'); g.evaluate("Drive.pack([...Drive.pick])"); ok('a zip file made over there',wait(lambda:'tree/sub/deep/c.txt' in zipfile.ZipFile(W+'/qa ops.zip').namelist()),last()); idle(); ok('   whole',zipfile.ZipFile(W+'/qa ops.zip').testzip() is None and os.stat(W+'/qa ops.zip').st_uid==uid and not [x for x in os.listdir(W) if 'part' in x],os.listdir(W))
    go(); g.evaluate("Drive.unzip(Drive.shown.find(e=>e.n==='good.zip'))"); ok('unpacked into a folder of its own',wait(lambda:rd('good/in/ner.txt')==b'n'*9000) and here('good/void'),last()); idle(); r=job('unzip',path=W+'/good.zip'); ok('   a second time beside it',here('good (1)/top.txt'),r)
    r=job('unzip',path=W+'/evil.zip'); ok('a zip that wants out of its folder stays in it',here('evil/fine.txt') and not here('out.txt') and not here('out2.txt') and not os.path.exists('/abs.txt') and not here('evil/ln') and '"skipped":3' in r,r)
    r=job('unzip',path=W+'/pass.zip'); ok('one with a password says so','password' in r and not here('pass'),r); r=job('unzip',path=W+'/broken.zip'); ok('a damaged one too','damaged' in r,r); r=job('unzip',path=W+'/crc.zip'); ok('   and one damaged inside','damaged' in r and not here('crc/top.txt'),r)
    # text
    go(); g.evaluate("View.open(Drive.shown.find(e=>e.n==='text.ini'))"); ok('a text can be changed',until(g,"!$('dvedit').hidden")); g.click('#dvedit'); until(g,"!!View.ed"); g.evaluate("(t=>{t.value=t.value.replace('two','zwei ü')})(View.ed.ta)"); shot(g,'ops-edit'); g.click('#dvsave'); ok('   and saved, with its line ends and mark',wait(lambda:rd('text.ini')==b'\xef\xbb\xbfone\r\nzwei \xc3\xbc\r\n'),rd('text.ini')); until(g,"!View.ed.busy"); ok('   then there is nothing left to save',g.evaluate("!View.ed.dirty"))
    g.evaluate("View.ed.ta.value+='x'"); put('text.ini',b'someone else'); g.click('#dvsave'); ok('not over what someone else changed',until(g,"/meantime/.test(document.body.innerText)") and rd('text.ini')==b'someone else'); g.evaluate("void View.close()"); ok('   and closing asks first',until(g,"$('ask').open")); g.go_back(); ok('   Back only takes the question away',until(g,"!$('ask').open&&View.on&&Drive.on")); g.wait_for_timeout(200); g.evaluate("void View.close()"); until(g,"$('ask').open"); g.click('#askNo'); ok('   no stays',g.evaluate("View.on")); g.wait_for_timeout(200); g.evaluate("void View.close()"); until(g,"$('ask').open"); g.click('#askYes'); ok('   yes goes',until(g,"!View.on&&Drive.on"))
    g.evaluate("View.open(Drive.shown.find(e=>e.n==='old.txt'))"); until(g,"!!document.querySelector('.dvp pre')"); ok('an old code page is only shown',g.evaluate("$('dvedit').hidden")); g.evaluate("void View.close()")
    # pinned, path
    g.evaluate("([p,n])=>Drive.pin(p,n)",[W+'/many','many']); g.evaluate("Drive.go('')"); ok('a pinned folder is on the first page',until(g,"/Pinned/.test($('dmain').innerText)&&/many/.test($('dmain').innerText)"),g.inner_text('#dmain')); shot(g,'ops-pins'); g.evaluate("void Drive.goTo()"); until(g,"$('txtDlg').open"); g.fill('#txtInput',W+'/to'); g.click('#txtOk'); ok('a typed path opens',until(g,"Drive.path.endsWith('/to')"))
    for w,h in ((1224,818),(412,860),(360,740)):
        g.set_viewport_size(dict(width=w,height=h)); g.evaluate("Store.set('dview','auto')"); go(); g.wait_for_timeout(300); shot(g,f'ops-{w}'); ok(f'nothing sticks out at {w}',g.evaluate("$('dmain').scrollWidth<=$('dmain').clientWidth+1"),g.evaluate("[$('dmain').scrollWidth,$('dmain').clientWidth,Drive.was]"))
    ok('no errors in the page',not errs(g),errs(g)[:4]); ok('the app is still running',proc.poll() is None)
if proc: proc.kill()
for d in (W,T): shutil.rmtree(d,ignore_errors=True)
done()
