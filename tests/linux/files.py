# The file browser against the real Linux app: looking, picking, previews, sending, getting, dropped connections. Run like console.py.
import sys,os,subprocess,tempfile,re,json,time,hashlib,zipfile,shutil,pwd; sys.path.insert(0,os.path.join(os.path.dirname(os.path.abspath(__file__)),'../web'))
from qa import *
import urllib.request as u
from PIL import Image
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
sha=lambda p: hashlib.sha256(open(p,'rb').read()).hexdigest()
home=pwd.getpwnam(USER).pw_dir; uid=pwd.getpwnam(USER).pw_uid; W=home+'/qa files'; shutil.rmtree(W,ignore_errors=True); shutil.rmtree(home+'/.local/share/Trash',ignore_errors=True)
for d in ('','/Photos','/Photos/deeper','/many','/empty'): os.makedirs(W+d)
for i in range(9):
    im=Image.effect_noise((1600,1200),40).convert('RGB'); im.paste((40*i%255,90,200-20*i),(100,100,1500,1100)); im.save(f'{W}/Photos/IMG_{i}.jpg',quality=88)
im=Image.new('RGB',(1200,800),'red'); im.paste('blue',(0,0,600,400)); ex=im.getexif(); ex[0x112]=6; im.save(W+'/Photos/turned.jpg',exif=ex)
im.save(W+'/Photos/deeper/needle in hay.png'); open(W+'/note ü.txt','w').write('Hällo\nline two\n<b>not bold</b>'); open(W+'/latin.txt','wb').write('Größe'.encode('cp1252')); open(W+'/thing.bin','wb').write(bytes(range(256))*40)
open(W+'/.secret','w').write('x'); open(W+'/big.dat','wb').write(os.urandom(30<<20)); open(W+'/broken.jpg','wb').write(b'\xff\xd8\xff\xe0junk'*50)
for i in range(3200): open(f'{W}/many/file {i}.txt','w').close()
if shutil.which('ffmpeg'): subprocess.run(['ffmpeg','-loglevel','error','-y','-f','lavfi','-i','testsrc2=s=640x360:d=20','-f','lavfi','-i','sine=d=20','-c:v','libvpx','-b:v','1500k','-c:a','libopus','-shortest',W+'/film.webm'])
subprocess.run(['chown','-R',f'{uid}',W]); open('/root/only-root.txt','w').write('no'); os.chmod('/root',0o700)
os.makedirs(W+'/locked'); os.chmod(W+'/locked',0o700) # root's
NAME='box '+os.urandom(3).hex(); seed.seed(); proc=None
def start():
    global proc; proc=subprocess.Popen([BIN,'agent'],env={**os.environ,'NR_DATA':D},stderr=open(D+'/err','a'))
def shot(g,n):
    if SHOTS: g.screenshot(path=f'{SHOTS}/{n}.png')
with sync_playwright() as p:
    g=page(p,*((412,860) if TOUCH else (1200,860)),touch=TOUCH,accept_downloads=True); login(g)
    code=g.evaluate("async()=>(await api('/api/installer/link',{name:'"+NAME+"'})).linux").split('/l/')[1].split(' ')[0]; ident='0f0f0f0f-aaaa-bbbb-cccc-'+os.urandom(6).hex()
    k=json.load(u.urlopen(u.Request('http://localhost:8790/api/enroll',json.dumps(dict(code=code,id=ident)).encode(),{'content-type':'application/json'})))
    json.dump(dict(server='http://localhost:8791',key=k['key'],name=k['name'],id=ident,user=USER),open(D+'/config.json','w')); start()
    H=f"allHosts.find(h=>h.id==='{ident}')"; ok('the PC is there',until(g,f"(loadHosts(),{H}?.online)",20)); shot(g,'tile')
    g.click('.host:has-text("'+NAME+'") [aria-label^="Files on"]'); ok('files open from the tile',until(g,"Drive.on&&document.querySelectorAll('.dplace').length>0",15),g.evaluate("[$('dmain').innerText,Drive.link.hist,Drive.link.pc?.iceConnectionState,Drive.link.pc?.signalingState,Drive.link.dc?.readyState]"))
    if not g.evaluate("Drive.link.up"): print(subprocess.run(f'tail -40 {D}/agent.log',shell=True,capture_output=True,text=True).stdout); proc.send_signal(3); time.sleep(1); print(open(D+'/err').read()[-14000:]); done()
    ok('   nobody counts as watching the screen',g.evaluate("!inSession")); ok('   with the drive and its room',g.evaluate("/free of/.test($('dmain').innerText)")); shot(g,'places')
    row=lambda n: f'#dmain .drow:has(.dn:text-is("{n}"))'
    names=lambda: g.evaluate("[...$('dmain').querySelectorAll('.drow')].map(r=>r.entry.n)")
    g.evaluate("w=>Drive.go(w)",W); ok('a folder opens',until(g,"document.querySelectorAll('.drow').length>5"),names()); n=names()
    ok('   folders first, then by name',n[:5]==['empty','locked','many','Photos'] + n[4:5] and 'note ü.txt' in n,n); ok('   hidden files stay hidden','.secret' not in n); shot(g,'folder')
    g.evaluate("Drive.optMenu()"); g.click('#dmenu button:has-text("Show hidden")'); ok('   until they are wanted',until(g,"Drive.shown.some(e=>e.n==='.secret')")); g.evaluate("Drive.optMenu()"); g.click('#dmenu button:has-text("Hide hidden")')
    g.evaluate("w=>Drive.go(w+'/locked')",W); ok('no way into what that person may not open',until(g,"/won.t|permission|allowed|denied/i.test($('dmain').innerText)"),g.inner_text('#dmain')); g.evaluate("Drive.back()"); until(g,"Drive.shown.length>5")
    r=g.evaluate("Drive.link.ask('read',{path:'/root/only-root.txt'},{until:m=>m.end}).then(()=>'read it',e=>e.message)"); ok("   nor to root's files",r!='read it',r)
    # pictures
    g.evaluate("w=>Drive.go(w+'/Photos')",W); ok('a folder of photos shows them',until(g,"document.querySelectorAll('.dgrid .dth img').length>=10",15),g.evaluate("document.querySelectorAll('.dth img').length")); g.wait_for_timeout(300); shot(g,'photos')
    sz=g.evaluate("(async()=>{const e=Drive.shown.find(e=>e.n==='turned.jpg'),b=await Drive.link.blob('view',{path:Drive.full(e),px:300},'image/jpeg');const i=await createImageBitmap(b);const c=document.createElement('canvas');c.width=i.width;c.height=i.height;const x=c.getContext('2d');x.drawImage(i,0,0);return [i.width,i.height,...x.getImageData(i.width-10,10,1,1).data.slice(0,3)]})()")
    ok('   turned the way the camera was held',sz[0]==200 and sz[1]==300 and sz[4]>200 and sz[2]<60,sz)
    g.click('.dgrid .drow >> nth=0'); ok('one opens large',until(g,"View.on&&View.pic()?.naturalWidth>1000&&!View.pic().className",15)); ok('   and says where it is among them','1 of 10' in g.inner_text('#dvfoot'),g.inner_text('#dvfoot')); shot(g,'photo')
    box=g.evaluate("(()=>{const r=View.pic().getBoundingClientRect();return [r.width,r.height]})()"); ok('   whole',box[0]<=g.viewport_size['width']+1 and box[1]<=g.viewport_size['height']+1,box)
    if not TOUCH:
        g.keyboard.press('ArrowRight'); ok('the next one',until(g,"View.i===1&&View.pic()?.naturalWidth>1000")); g.mouse.move(400,400); g.mouse.wheel(0,-600); ok('the wheel goes closer',until(g,"View.z.s>1.5"))
        g.mouse.move(600,400); g.mouse.down(); g.mouse.move(500,350,steps=6); g.mouse.up(); ok('   and it can be moved',g.evaluate("View.z.x<0")); g.mouse.wheel(0,3000); until(g,"View.z.s===1")
        g.mouse.move(800,400); g.mouse.down(); g.mouse.move(300,400,steps=5); g.mouse.up(); ok('a swipe goes on',until(g,"View.i===2")); g.wait_for_timeout(400); g.mouse.dblclick(500,400); ok('a double click goes closer',until(g,"View.z.s===2.5")); g.mouse.dblclick(500,400); until(g,"View.z.s===1")
        g.keyboard.press('Escape'); ok('Escape closes the picture, not the files',until(g,"!View.on&&Drive.on"))
    else:
        g.go_back(); ok('Back closes the picture, not the files',until(g,"!View.on&&Drive.on")); g.wait_for_timeout(200); g.go_back(); ok('   and again leaves the folder',until(g,"w=>1") and until(g,f"Drive.path==={json.dumps(W)}&&Drive.on"),g.evaluate("[Drive.path,Drive.on]"))
    g.evaluate("w=>Drive.go(w)",W); until(g,"Drive.shown.length>8")
    def view(n): g.evaluate("View.close()"); g.evaluate("n=>View.open(Drive.shown.find(e=>e.n===n))",n)
    view('note ü.txt'); ok('a text',until(g,"document.querySelector('.dvp pre')?.textContent.includes('Hällo')")); ok('   as text, not as a page',g.evaluate("!document.querySelector('.dvp pre b')")); shot(g,'text')
    view('latin.txt'); ok('   an old Windows one too',until(g,"document.querySelector('.dvp pre')?.textContent==='Größe'")); view('thing.bin'); ok('something without a preview says so',until(g,"/no preview/.test($('dvstage').innerText)"))
    view('broken.jpg'); ok('a damaged picture says so',until(g,"/can.t be shown|damaged/.test($('dvstage').innerText)"),g.inner_text('#dvstage'))
    if os.path.exists(W+'/film.webm'):
        view('film.webm'); ok('a film plays while it comes',until(g,"document.querySelector('.dvp video')?.currentTime>.5",15),g.evaluate("[!!navigator.serviceWorker.controller,$('dvstage').innerText,document.querySelector('.dvp video')?.error?.message,document.querySelector('.dvp video')?.src]"))
        g.evaluate("document.querySelector('.dvp video').currentTime=15"); ok('   and jumps',until(g,"document.querySelector('.dvp video').currentTime>15.3",10)); shot(g,'film')
    g.evaluate("View.close()")
    # many
    t=time.time(); g.evaluate("w=>Drive.go(w+'/many')",W); ok('3200 files',until(g,"Drive.shown.length===3200",15)); print(f'   in {time.time()-t:.1f} s'); ok('   not all drawn at once',g.evaluate("document.querySelectorAll('.drow').length<700")); ok('   in the order people count',names()[1:3]==['file 1.txt','file 2.txt'],names()[:4])
    # search
    g.evaluate("w=>Drive.go(w)",W); until(g,"Drive.shown.length>5&&Drive.shown.length<100"); g.click('#dfind'); g.fill('#dq','hay needle'); ok('search finds it further down',until(g,"Drive.shown.length===1&&Drive.shown[0].n==='needle in hay.png'"),names()); g.evaluate("View.open(Drive.shown[0])"); ok('   and opens it',until(g,"View.pic()?.naturalWidth===1200")); g.evaluate("View.close();Drive.endFind()")
    # get
    g.evaluate("w=>Drive.go(w)",W); until(g,"Drive.shown.some(e=>e.n==='big.dat')")
    t=time.time()
    with g.expect_download(timeout=60000) as d: g.evaluate("Drive.get([Drive.shown.find(e=>e.n==='big.dat')])")
    print(f'   {30/(time.time()-t):.0f} MB/s')
    ok('30 MB arrive whole',sha(d.value.path())==sha(W+'/big.dat')); g.wait_for_timeout(200); shot(g,'got')
    with g.expect_download(timeout=60000) as d: g.evaluate("Drive.get([Drive.shown.find(e=>e.n==='Photos')])")
    z=zipfile.ZipFile(d.value.path()); ok('a folder comes as one zip',z.testzip() is None and 'Photos/deeper/needle in hay.png' in z.namelist() and z.read('Photos/IMG_3.jpg')==open(W+'/Photos/IMG_3.jpg','rb').read(),z.namelist()); ok('   named after it',d.value.suggested_filename=='Photos.zip',d.value.suggested_filename)
    # a dropped connection in the middle
    open(W+'/slow.dat','wb').write(os.urandom(90<<20)); os.chown(W+'/slow.dat',uid,uid); g.evaluate("Drive.go(Drive.path,{keep:true})"); until(g,"Drive.shown.some(e=>e.n==='slow.dat')")
    with g.expect_download(timeout=90000) as d:
        g.evaluate("window.showSaveFilePicker=undefined;Drive.get([Drive.shown.find(e=>e.n==='slow.dat')])"); hit=until(g,"DX.all.at(-1).got>5e6&&DX.all.at(-1).got<8e7",20); g.evaluate("Drive.link.pc.close();Drive.link.pc.onconnectionstatechange?.()")
    ok('a download goes on after a dropped connection, and is whole',hit and sha(d.value.path())==sha(W+'/slow.dat'),hit)
    # send
    src=tempfile.mkdtemp(); open(src+'/hello wörld.txt','w').write('hi'); open(src+'/up.dat','wb').write(os.urandom(60<<20)); os.utime(src+'/hello wörld.txt',(1600000000,1600000000)); open(src+'/zero','w').close()
    g.evaluate("w=>Drive.go(w+'/empty')",W); until(g,"Drive.path.endsWith('/empty')&&/empty/.test($('dmain').innerText)"); shot(g,'empty'); g.click('#dadd'); ok('the button offers what there is',g.is_visible('#dmenu button:has-text("New folder")')); shot(g,'menu'); g.evaluate("Drive.menu()")
    g.set_input_files('#dfiles',[src+'/hello wörld.txt',src+'/zero']); f=W+'/empty/hello wörld.txt'; ok('files are sent',wait(lambda:open(f).read()=='hi' and os.path.exists(W+'/empty/zero'))); ok('   they belong to that person and keep their date',os.stat(f).st_uid==uid and int(os.stat(f).st_mtime)==1600000000,os.stat(f)); ok('   and show up',until(g,"Drive.shown.length===2"),names())
    g.set_input_files('#dfiles',[src+'/hello wörld.txt']); ok('   the same again gets a number',wait(lambda:os.path.exists(W+'/empty/hello wörld (1).txt')),os.listdir(W+'/empty'))
    g.wait_for_timeout(700); g.set_input_files('#dfiles',[src+'/up.dat']); hit=until(g,"DX.all.at(-1).got>1.2e7",20); shot(g,'sending'); proc.kill(); proc.wait(); g.wait_for_timeout(500); part=[x for x in os.listdir(W+'/empty') if x.endswith('.nr-part')]; have=part and os.path.getsize(W+'/empty/'+part[0]); start(); ok('an upload survives a restart of the app there',hit and have and wait(lambda:os.path.exists(W+'/empty/up.dat') and sha(W+'/empty/up.dat')==sha(src+'/up.dat'),60),(hit,have,os.listdir(W+'/empty'),g.evaluate("DX.all.at(-1).err")))
    ok('   and leaves nothing behind',wait(lambda:not [x for x in os.listdir(W+'/empty') if x.endswith('.nr-part')]),os.listdir(W+'/empty'))
    os.rename(src+'/up.dat',src+'/stop.dat'); g.set_input_files('#dfiles',[src+'/stop.dat']); until(g,"DX.all.at(-1).got>4e6"); g.click('#dx .dxh .ibtn'); ok('stopping one takes it away again',wait(lambda:not [x for x in os.listdir(W+'/empty') if 'stop' in x]),os.listdir(W+'/empty'))
    # what goes wrong on the way
    A=W+'/audit'; os.makedirs(A+'/many'); os.makedirs(A+'/real/in'); open(A+'/real/in/x.txt','w').write('x'); os.symlink(A+'/real',A+'/link')
    for i in range(300): open(f'{A}/many/s{i}.txt','w').write(str(i))
    open(A+'/chg.dat','wb').write(os.urandom(70<<20)); subprocess.run(['chown','-R','-h',f'{uid}:{uid}',A])
    g.evaluate("p=>Drive.go(p)",A); until(g,"Drive.shown.some(e=>e.n==='chg.dat')")
    with g.expect_download(timeout=30000) as d: g.evaluate("Drive.get([Drive.shown.find(e=>e.n==='link')])")
    z=zipfile.ZipFile(d.value.path()); ok('a link to a folder brings what is in it','link/in/x.txt' in z.namelist(),z.namelist())
    drop="Drive.link.pc.close();Drive.link.pc.onconnectionstatechange?.()"
    g.evaluate("Drive.get([Drive.shown.find(e=>e.n==='chg.dat')])"); hit=until(g,"DX.all.at(-1).got>3e6",20); g.evaluate(drop); open(A+'/chg.dat','ab').write(b'more'); ok('a file that changed in between says so, and does not hang',until(g,"DX.all.at(-1).st==='bad'&&/changed/.test(DX.all.at(-1).err)",30),g.evaluate("[DX.all.at(-1).st,DX.all.at(-1).err,DX.all.at(-1).got]"))
    with g.expect_download(timeout=60000) as d: g.click('#dx button.btn:has-text("Try again")')
    ok('   and Try again gets the new one whole',sha(d.value.path())==sha(A+'/chg.dat'))
    os.chmod(A+'/chg.dat',0); g.evaluate("Drive.get([Drive.shown.find(e=>e.n==='chg.dat')])"); ok('a file that may not be read says so',until(g,"DX.all.at(-1).st==='bad'",10),g.evaluate("DX.all.at(-1).err")); g.evaluate("DX.clear()")
    g.evaluate("p=>Drive.go(p)",W+'/Photos'); until(g,"document.querySelectorAll('.drow img').length>0"); g.evaluate("for(const u of Drive.thumbs.values())typeof u==='string'&&URL.revokeObjectURL(u);Drive.thumbs.clear();Drive.go(Drive.path,{keep:true})"); g.wait_for_timeout(30); g.evaluate(drop); ok('small pictures come back after a dropped connection',until(g,"[...document.querySelectorAll('.drow.pic')].filter(b=>/jpe?g|png/i.test(b.entry.n)&&!/broken/.test(b.entry.n)).slice(0,3).every(b=>b.querySelector('img'))",15))
    g.evaluate("(()=>{const m=$('dmain'),b=document.querySelector('.drow.pic');Drive.thumbs.clear();b.querySelector('img')?.remove();Drive.busy=4;Drive.see(b,true);Drive.see(b,false);Drive.see(b,true);Drive.busy=0;Drive.queue(async()=>{});window.B=b})()"); ok('   and one that left and came back at once',until(g,"!!B.querySelector('img')",6))
    g.evaluate("View.open(Drive.shown.find(e=>/jpe?g/i.test(e.n)&&e.s>7e5)||Drive.shown.find(e=>!e.d))"); g.evaluate("View.clear();View.show()"); g.evaluate(drop); ok('   and so does the large one',until(g,"View.pic()?.naturalWidth>100",15),g.inner_text('#dvstage')); g.evaluate("View.close()")
    src2=tempfile.mkdtemp(); 
    for i in range(200): open(f'{src2}/n{i}.txt','w').write(str(i))
    g.evaluate("p=>Drive.go(p)",W+'/empty'); until(g,"Drive.path.endsWith('/empty')"); t=time.time(); g.set_input_files('#dfiles',[f'{src2}/n{i}.txt' for i in range(200)]); ok('200 small files at once',wait(lambda:len([x for x in os.listdir(W+'/empty') if x.startswith('n')])==200,30) and until(g,"!DX.busyAny()")); print(f'   in {time.time()-t:.1f} s'); ok('   each with its own content',all(open(f'{W}/empty/n{i}.txt').read()==str(i) for i in range(200)))
    for i in range(200): os.remove(f'{W}/empty/n{i}.txt')
    # sent again from a new connection while the old one isn't known to be dead yet
    r=g.evaluate("""async(dir)=>{const f=new File([new Uint8Array(9e6).fill(7)],'two.dat',{lastModified:5e11}),A=Drive.link,B=new FsLink(Drive.h);await B.ready();const id=++A.n;await A.ask('put',{dir,name:f.name,size:f.size,mod:f.lastModified},{id});
      const m=new Uint8Array(4+50000).fill(7);new DataView(m.buffer).setUint32(0,id,true);A.dc.send(m);await sleep(200);DX.put(Drive.h,B,dir,f,f.name);const t=DX.all.at(-1);while(t.st==='run'||t.st==='wait')await sleep(50);A.dc.send(m);const late=await A.ask('fin',{},{id}).then(()=>'ok',e=>e.message);B.close();return [t.st,t.err,late]}""",W+'/empty'); ok('a newer connection goes on with a file, the older one spoils nothing',r[0]=='ok' and open(W+'/empty/two.dat','rb').read()==b'\x07'*9000000 and not [x for x in os.listdir(W+'/empty') if x.endswith('.nr-part')],(r,os.listdir(W+'/empty')))
    r=g.evaluate("dir=>Drive.link.ask('put',{dir,name:'huge.bin',size:9e15,mod:1}).then(()=>'taken',e=>e.message)",W+'/empty'); ok('a file with no room for it is refused at once','room' in r and not os.path.exists(W+'/empty/huge.bin') and not [x for x in os.listdir(W+'/empty') if 'huge' in x],r)
    # nonsense
    r=g.evaluate(r"""async()=>{const L=Drive.link,ops=['places','ls','find','read','view','zip','info','du','copy','move','pack','unzip','open','put','fin','mkdir','ren','del','stop','x',''],bad=['','/','..','/nope','\u0000','a'.repeat(5000),'/proc/self/mem','/dev/zero','/dev/tty','//','C:\\',null,5,{},[]],R=a=>a[Math.random()*a.length|0];
      for(let i=0;i<600;i++){L.dc.send(JSON.stringify({id:R([i+1e6,i+1e6,0,-1,'a',2**31]),op:R(ops.filter(o=>o!=='del')),path:R(bad),paths:R([[],['/nope'],['/dev/zero'],5]),name:R(bad),dir:R(['/nope','\u0000','/dev']),q:R(bad),off:R([0,-1,2**52,'x']),len:R([0,-5,2**52]),size:R([0,-1,2**52]),px:R([0,-1,1e9])}));if(i%7===0)L.dc.send(crypto.getRandomValues(new Uint8Array(R([1,3,4,5,60000]))));if(i%40===0)await sleep(60)}
      for(const x of ['','{','[]','null','{"id":1}'])L.dc.send(x);await sleep(1500);return (await L.ask('places')).places.length}"""); ok('nonsense is survived',r>0 and proc.poll() is None,(r,proc.poll()))
    g.evaluate("p=>Drive.go(p)",W+'/empty'); until(g,"Drive.path.endsWith('/empty')")
    # change
    g.evaluate("Drive.go(Drive.path,{keep:true})"); until(g,"Drive.shown.length>=4"); g.evaluate("void Drive.mkdir()"); g.wait_for_timeout(200); g.fill('#txtInput','New/one'); g.click('#txtOk'); ok('a new folder, with a name that is allowed',wait(lambda:os.path.isdir(W+'/empty/one') or os.path.isdir(W+'/empty/New_one')),os.listdir(W+'/empty'))
    until(g,"Drive.shown.some(e=>e.d)"); g.evaluate("void Drive.rename(Drive.shown.find(e=>e.n==='zero'))"); g.wait_for_timeout(200); g.fill('#txtInput','one.txt'); g.click('#txtOk'); ok('rename',wait(lambda:os.path.exists(W+'/empty/one.txt'))); until(g,"Drive.shown.some(e=>e.n==='one.txt')")
    g.evaluate("void Drive.rename(Drive.shown.find(e=>e.n==='one.txt'))"); g.wait_for_timeout(200); g.fill('#txtInput','up.dat'); g.click('#txtOk'); ok('   never over another file',until(g,"/already something/.test(document.body.innerText)") and os.path.exists(W+'/empty/one.txt'))
    b=g.locator('#dmain .drow').filter(has_text='one.txt').first; b.scroll_into_view_if_needed(); bb=b.bounding_box(); g.mouse.move(bb['x']+80,bb['y']+20); g.mouse.down(); g.wait_for_timeout(600); g.mouse.up(); ok('holding one picks it',g.evaluate("Drive.pick.size===1&&!$('dsel').hidden")); shot(g,'picked')
    g.click('#dsel [aria-label=Delete]'); g.click('#askYes'); ok('delete puts it in the trash',wait(lambda:os.path.exists(home+'/.local/share/Trash/files/one.txt') and not os.path.exists(W+'/empty/one.txt')))
    r=g.evaluate("Drive.link.ask('del',{paths:['/']}).then(()=>'gone',e=>e.message)"); ok('   but not a whole drive','whole drive' in r,r)
    if not TOUCH: g.keyboard.press('Escape'); g.wait_for_timeout(100); g.keyboard.press('Escape')
    else: g.click('#dclose')
    ok('it closes, and the list is there',until(g,"!Drive.on&&!$('hosts').hidden")); g.wait_for_timeout(400); ok('   with the address as before',g.evaluate("!location.hash&&!history.state?.nr"),g.evaluate("[location.hash,JSON.stringify(history.state)]"))
    ok('no errors in the page',not errs(g),errs(g)[:4])
if proc: proc.kill()
for d in (W,home+'/.local/share/Trash'): shutil.rmtree(d,ignore_errors=True)
done()
