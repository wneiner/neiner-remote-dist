# The real Windows app through the real page: the file browser, whether it knows a place to type, and what it says about waking.
import sys,os,time,json,subprocess,shutil,hashlib,zipfile,tempfile,ctypes
sys.path.insert(0,os.path.join(os.path.dirname(__file__),'..','web')); import qa; from qa import *; from PIL import Image,ImageGrab
import threading,io,base64
qa.U=U=os.environ['NR_URL']; w8=threading.Timer(420,lambda:(print('FAIL took more than 7 minutes',flush=True),os._exit(3))); w8.daemon=True; w8.start()
u32=ctypes.windll.user32
def pic(name,im=None): im=(im or ImageGrab.grab()).convert('RGB'); im.thumbnail((640,640)); b=io.BytesIO(); im.save(b,'JPEG',quality=50); print(f'===JPG {name}\n'+base64.b64encode(b.getvalue()).decode()+'\n===END',flush=True)
def wait(f,s=10):
    t=time.time()
    while time.time()-t<s:
        try:
            if f(): return True
        except Exception: pass
        time.sleep(.1)
    return False
sha=lambda p: hashlib.sha256(open(p,'rb').read()).hexdigest()
home=os.environ['USERPROFILE']; W=home+'\\nr qa'; shutil.rmtree(W,ignore_errors=True); os.makedirs(W+'\\Photos\\deeper'); os.makedirs(W+'\\in')
for i in range(8): im=Image.effect_noise((1600,1200),40).convert('RGB'); im.paste((30*i,90,200-20*i),(100,100,1500,1100)); im.save(f'{W}\\Photos\\IMG_{i}.jpg',quality=88)
open(W+'\\Photos\\deeper\\needle in hay.txt','w').write('x'); open(W+'\\note ü.txt','w',encoding='utf-8').write('Hällo'); open(W+'\\big.dat','wb').write(os.urandom(40<<20)); open(W+'\\hid.txt','w').write('x'); subprocess.run(['attrib','+h',W+'\\hid.txt'])
with sync_playwright() as p:
    g=page(p,1200,860,url=U,accept_downloads=True); login(g); ok('the PC is there',until(g,"allHosts.some(h=>h.online&&h.name==='Real PC')",40000)); H="allHosts.find(h=>h.online&&h.name==='Real PC')"
    g.click('.host:has-text("Real PC") [aria-label^="Files on"]'); ok('files open from the tile',until(g,"Drive.on&&document.querySelectorAll('.dplace').length>2",20000),g.evaluate("$('dmain').innerText")); t=g.inner_text('#dmain'); print('  ',t.replace('\n',' | ')[:300]); ok('   Desktop, Documents, Downloads and C:',all(x in t for x in ('Desktop','Documents','Downloads','C:')),t); g.screenshot(path='files-places.png')
    pl=g.evaluate("Drive.places"); ok('   the folders are where that person has them',any(x['path'].lower()==(home+'\\Downloads').lower() for x in pl),pl)
    g.evaluate("w=>Drive.go(w)",W); ok('a folder',until(g,"Drive.shown.length===4"),g.evaluate("Drive.shown.map(e=>e.n)")); ok('   what Windows hides stays hidden',g.evaluate("Drive.list.some(e=>e.n==='hid.txt'&&e.h)&&!Drive.shown.some(e=>e.n==='hid.txt')")); print('   crumbs:',g.inner_text('#dcrumb').replace('\n',' > '))
    r=g.evaluate("Drive.link.ask('ls',{path:'C:\\\\Windows\\\\System32\\\\config\\\\systemprofile'},{until:m=>!m.more}).then(m=>'listed '+m.list.length,e=>e.message)"); print('   system folder:',r)
    g.evaluate("w=>Drive.go(w+'\\\\Photos')",W); t0=time.time(); ok('photos show themselves',until(g,"document.querySelectorAll('.dgrid .dth img').length===8",20000)); print(f'   in {time.time()-t0:.1f} s'); g.screenshot(path='files-photos.png'); pic('photos',Image.open('files-photos.png'))
    g.click('.dgrid .drow >> nth=2'); ok('one large',until(g,"View.pic()?.naturalWidth>1000&&!View.pic().className",15000)); g.evaluate("View.close()")
    g.evaluate("w=>Drive.go(w)",W); until(g,"Drive.shown.length===4"); g.evaluate("View.open(Drive.shown.find(e=>e.n==='note ü.txt'))"); ok('a text',until(g,"document.querySelector('.dvp pre')?.textContent==='Hällo'")); g.evaluate("View.close()")
    g.click('#dfind'); g.fill('#dq','needle'); ok('search',until(g,"Drive.shown.length===1&&Drive.shown[0].n==='needle in hay.txt'"),g.evaluate("Drive.shown.map(e=>e.n)")); g.evaluate("Drive.endFind()"); g.evaluate("w=>Drive.go(w)",W); until(g,"Drive.shown.length===4")
    with g.expect_download(timeout=90000) as d: t0=time.time(); g.evaluate("Drive.get([Drive.shown.find(e=>e.n==='big.dat')])")
    q=d.value.path(); print(f'   40 MB in {time.time()-t0:.1f} s'); ok('a big file arrives whole',sha(q)==sha(W+'\\big.dat'))
    with g.expect_download(timeout=60000) as d: g.evaluate("Drive.get([Drive.shown.find(e=>e.n==='Photos')])")
    z=zipfile.ZipFile(d.value.path()); ok('a folder as a zip',z.testzip() is None and 'Photos/deeper/needle in hay.txt' in z.namelist(),z.namelist())
    src=tempfile.mkdtemp(); open(src+'\\up.dat','wb').write(os.urandom(50<<20)); g.evaluate("w=>Drive.go(w+'\\\\in')",W); until(g,"Drive.path.endsWith('in')"); g.wait_for_timeout(300); g.set_input_files('#dfiles',[src+'\\up.dat']); until(g,"DX.all.at(-1).got>1e7",20000); g.evaluate("Drive.link.pc.close();Drive.link.pc.onconnectionstatechange?.()")
    ok('an upload goes on after a dropped connection, and is whole',wait(lambda:sha(W+'\\in\\up.dat')==sha(src+'\\up.dat'),60),os.listdir(W+'\\in')); ok('   nothing left behind',wait(lambda:os.listdir(W+'\\in')==['up.dat']),os.listdir(W+'\\in'))
    who=subprocess.run(['powershell','-NoProfile','-Command',f"(Get-Acl '{W}\\in\\up.dat').Owner"],capture_output=True,text=True).stdout.strip(); ok("   and isn't the system's",'SYSTEM' not in who,who)
    ok('a new folder',g.evaluate("Drive.link.ask('mkdir',{path:Drive.path,name:'one: two'}).then(()=>1,e=>e.message)")==1 and os.path.isdir(W+'\\in\\one_ two'),os.listdir(W+'\\in')); ok('rename, only the case',g.evaluate("Drive.link.ask('ren',{path:Drive.path+'\\\\up.dat',name:'UP.dat'}).then(()=>1,e=>e.message)")==1 and 'UP.dat' in os.listdir(W+'\\in'),os.listdir(W+'\\in'))
    n="(New-Object -ComObject Shell.Application).Namespace(10).Items()|%{$_.Name}"; r=g.evaluate("Drive.link.ask('del',{paths:[Drive.path+'\\\\UP.dat',Drive.path+'\\\\one_ two']}).then(()=>1,e=>e.message)"); ok('delete',r==1 and os.listdir(W+'\\in')==[],(r,os.listdir(W+'\\in'))); b=subprocess.run(['powershell','-NoProfile','-Command',n],capture_output=True,text=True).stdout; ok("   it is in that person's Recycle Bin",'UP' in b and 'one_ two' in b,b[-300:])
    # what the PC does by itself, as the person who is signed in
    job=lambda op,**a: g.evaluate("([op,a])=>Drive.link.ask(op,a,{until:m=>m.ok||m.clash}).then(m=>m,e=>({err:e.message}))",[op,a]); own=lambda f: subprocess.run(['powershell','-NoProfile','-Command',f"(Get-Acl -LiteralPath '{f}').Owner"],capture_output=True,text=True).stdout.strip()
    r=job('copy',paths=[W+'\\Photos',W+'\\big.dat'],dir=W+'\\in',how='both'); ok('a copy on that PC',r.get('ok') and not r['skipped'] and sha(W+'\\in\\big.dat')==sha(W+'\\big.dat') and os.path.exists(W+'\\in\\Photos\\deeper\\needle in hay.txt'),r); ok("   isn't the system's",'SYSTEM' not in own(W+'\\in\\big.dat'),own(W+'\\in\\big.dat'))
    open(W+'\\in\\note ü.txt','w').write('old'); r=job('copy',paths=[W+'\\note ü.txt'],dir=W+'\\in',how='replace'); ok('   one that gives way goes to the Recycle Bin',r.get('ok') and not r['skipped'] and open(W+'\\in\\note ü.txt',encoding='utf-8').read()=='Hällo' and 'note' in subprocess.run(['powershell','-NoProfile','-Command',n],capture_output=True,text=True).stdout,r)
    r=job('copy',paths=['C:\\Windows\\System32\\config\\SAM'],dir=W+'\\in',how='both'); ok('   not what that person may not read',not os.path.exists(W+'\\in\\SAM'),r)
    r=job('pack',paths=[W+'\\in\\Photos'],dir=W+'\\in',name='p'); r2=job('unzip',path=W+'\\in\\p.zip'); ok('zipped and unpacked there',r.get('ok') and r2.get('ok') and sha(W+'\\in\\p\\Photos\\IMG_3.jpg')==sha(W+'\\Photos\\IMG_3.jpg'),(r,r2)); r=job('move',paths=[W+'\\in\\p'],dir=W,how='both'); ok('moved',r.get('ok') and os.path.exists(W+'\\p\\Photos') and not os.path.exists(W+'\\in\\p'),r)
    g.evaluate("w=>Drive.go(w+'\\\\in')",W); until(g,"Drive.shown.some(e=>e.n==='note ü.txt')"); g.evaluate("Store.set('dview','det');Drive.draw(true)"); g.screenshot(path='files-details.png'); pic('details',Image.open('files-details.png')); g.evaluate("View.open(Drive.shown.find(e=>e.n==='note ü.txt'))"); until(g,"!$('dvedit').hidden"); g.click('#dvedit'); g.evaluate("View.ed.ta.value+=' again'"); g.click('#dvsave'); ok('a text is changed and saved',wait(lambda:open(W+'\\in\\note ü.txt',encoding='utf-8').read()=='Hällo again'),g.evaluate("document.body.innerText.slice(-300)")); until(g,"!View.ed.busy"); g.evaluate("void View.close()")
    r=g.evaluate("Drive.link.ask('del',{paths:['C:\\\\']}).then(()=>'gone',e=>e.message)"); ok('   never a whole drive','whole drive' in r,r); g.evaluate("Drive.close()"); ok('   no script errors',not errs(g),errs(g)[:3])
    # ---- is that a place to type?
    form=r'''Add-Type -AssemblyName System.Windows.Forms;$f=New-Object Windows.Forms.Form;$f.Text='nrform';$f.StartPosition='Manual';$f.Left=0;$f.Top=0;$f.Width=700;$f.Height=560;$f.TopMost=$true
$y=20;foreach($k in 'text','readonly','password','button','label','rich'){if($k -eq 'button'){$c=New-Object Windows.Forms.Button}elseif($k -eq 'label'){$c=New-Object Windows.Forms.Label}elseif($k -eq 'rich'){$c=New-Object Windows.Forms.RichTextBox}else{$c=New-Object Windows.Forms.TextBox;$c.Multiline=$k -ne 'password';$c.ReadOnly=$k -eq 'readonly';if($k -eq 'password'){$c.UseSystemPasswordChar=$true}}
$c.Left=20;$c.Top=$y;$c.Width=600;$c.Height=50;$c.Text=$k;$f.Controls.Add($c);$y+=80};[Windows.Forms.Application]::Run($f)'''
    fp=subprocess.Popen(['powershell','-NoProfile','-STA','-WindowStyle','Hidden','-Command',form]); wait(lambda:u32.FindWindowW(None,'nrform'),30); time.sleep(1.5)
    g.evaluate(f"startSession({H})"); ok('connected to the screen',until(g,"S.connected&&!!S.info&&S.info.w>0",30000)); g.wait_for_timeout(1500)
    g.evaluate("""()=>{const o=onTyping;window.__ty={};onTyping=m=>{__ty[m.n]=m.on};window.askAt=async(x,y)=>{const p=[Math.round(x/S.info.w*65535),Math.round(y/S.info.h*65535)];sendButton(0,true,p);sendButton(0,false,p);const n=Kb.asked=(Kb.asked||0)+1,t=performance.now();ctl({cmd:'typing?',id:n});while(!(n in __ty)&&performance.now()-t<6000)await sleep(20);return [__ty[n],Math.round(performance.now()-t)]}}""")
    pic('form')
    r=g.evaluate("p=>Drive.link.ask('open',{path:p},{until:m=>m.ok}).then(()=>1,e=>e.message)",W+'\\note ü.txt'); ok('a file opens on their screen',r==1 and wait(lambda:'note ü' in subprocess.run(['powershell','-NoProfile','-Command',"[Console]::OutputEncoding=[Text.Encoding]::UTF8;Get-Process|%{$_.MainWindowTitle}"],capture_output=True,encoding='utf-8').stdout,20),r); subprocess.run(['taskkill','/f','/im','notepad.exe'],capture_output=True); time.sleep(1)
    class PT(ctypes.Structure): _fields_=[('x',ctypes.c_long),('y',ctypes.c_long)]
    o=PT(0,0); u32.ClientToScreen(ctypes.c_void_p(u32.FindWindowW(None,'nrform')),ctypes.byref(o))
    for i,(k,want) in enumerate((('text',True),('readonly',False),('password',True),('button',False),('rich',True),('label',False))):
        j=['text','readonly','password','button','label','rich'].index(k); a=g.evaluate("([x,y])=>askAt(x,y)",[o.x+300,o.y+20+80*j+(12 if k=='password' else 25)]); ok(f'{k}: {"a place to type" if want else "not a place to type"}',a[0]==want,a); print('  ',a[1],'ms')
    r=g.evaluate("""async([x,y])=>{const at=(yy)=>[Math.round(x/S.info.w*65535),Math.round(yy/S.info.h*65535)],bad=[];for(let i=0;i<12;i++){const a=at(y+260),b=at(y+25);sendButton(0,true,a);sendButton(0,false,a);ctl({cmd:'typing?',id:Kb.asked=(Kb.asked||0)+1});await sleep(i*15);sendButton(0,true,b);sendButton(0,false,b);const n=Kb.asked=Kb.asked+1,t=performance.now();ctl({cmd:'typing?',id:n});while(!(n in __ty)&&performance.now()-t<4000)await sleep(10);if(__ty[n]!==true)bad.push([i,__ty[n]]);await sleep(120)}return bad}""",[o.x+300,o.y+20]); ok('a button and then at once a text box, 12 times: the last tap counts',not r,r)
    fp.kill()
    html=os.path.abspath('typing.html'); open(html,'w').write('<title>nrweb</title><body style="margin:0;font:30px sans-serif"><div style="height:120px">Just some words to read here</div><input style="display:block;height:80px;width:600px" value=box><div contenteditable style="height:100px;width:600px;background:#efe">editable</div><button style="display:block;height:80px;width:600px">press</button><input readonly style="display:block;height:80px;width:600px" value=fixed>')
    edge=next((x for x in (r'C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe',r'C:\Program Files\Google\Chrome\Application\chrome.exe') if os.path.exists(x)),None)
    ep=subprocess.Popen([edge,'--user-data-dir='+tempfile.mkdtemp(),'--no-first-run','--no-default-browser-check','--window-position=0,0','--window-size=800,700','--app=file:///'+html.replace('\\','/')]); h=0
    def find():
        global h; h=u32.FindWindowW('Chrome_WidgetWin_1','nrweb'); return h
    wait(find,40); time.sleep(3); u32.SetForegroundWindow(ctypes.c_void_p(h)); R=(ctypes.c_long*4)(); r1=u32.FindWindowExW(ctypes.c_void_p(h),None,'Chrome_RenderWidgetHostHWND',None); u32.GetWindowRect(ctypes.c_void_p(r1 or h),R); print('   page at',list(R)); pic('web')
    for k,y,want in (('a web text box',160,True),('words on a web page',60,False),('an editable part of a page',250,True),('a web button',340,False),('a web box that is fixed',420,False)):
        a=g.evaluate("([x,y])=>askAt(x,y)",[R[0]+200,R[1]+y]); ok(f'{k}: {"a place to type" if want else "not a place to type"}',a[0]==want,a); print('  ',a[1],'ms')
    ep.kill(); np=subprocess.Popen(['notepad.exe']); time.sleep(4); nh=u32.GetForegroundWindow(); u32.GetWindowRect(ctypes.c_void_p(nh),R); a=g.evaluate("([x,y])=>askAt(x,y)",[(R[0]+R[2])//2,(R[1]+R[3])//2]); ok('Notepad: a place to type',a[0] is True,(a,list(R))); pic('notepad'); np.kill(); g.evaluate("disconnect()")
    # ---- waking
    r=g.evaluate(f"runAndWait({H}.id,'checkup',{{secs:120}}).then(r=>r,e=>'ERR '+e.message)"); print('   checkup:',str(r)[:200]); f=os.path.join(os.environ['ProgramData'],'NeinerRemote','wake.json'); print('   wake.json:',subprocess.run(['cmd','/c','type',f],capture_output=True,text=True).stdout[:300]); ok('the checkup looked at waking',until(g,f"(loadHosts(),!!{H}?.info.wol)",30000),g.evaluate(f"JSON.stringify({H}.info)")[:400]); print('   wol:',g.evaluate(f"JSON.stringify({H}.info.wol)"))
    ok('no script errors',not errs(g),errs(g)[:3])
shutil.rmtree(W,ignore_errors=True); done()
