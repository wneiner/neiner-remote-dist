# Tabs, side by side, older PCs, recording, fullscreen.
from qa import *
seed.seed(); only=sys.argv[1:]
def T(k): return not only or k in only
with sync_playwright() as p:
    if T('tabs'):
        c=ctx(p); a=c.new_page(); a.goto(U); a.wait_for_timeout(200); b=c.new_page(); b.goto(U); a.bring_to_front(); login(a); b.bring_to_front(); ok('signing in in one tab signs in the other',until(b,"!$('hosts').hidden&&document.querySelector('.host')",4000))
        session(b); a.evaluate("$('logout').click()"); ok('signing out in one tab ends the session in the other',until(b,"!$('login').hidden&&!S.pc",4000)); c.close()
    if T('pane'):
        g=page(p); login(g); g.evaluate("openSplit(['a1','d4'])"); g.wait_for_timeout(700); fs=[f for f in g.frames if f!=g.main_frame]; ok('two PCs open side by side',len(fs)==2 and all(f.evaluate("S.host?.name")for f in fs),[f.evaluate("S.host?.name") for f in fs])
        fs[0].evaluate("setTimeout(sessionExpired,50)&&0")
        g.wait_for_timeout(600)
        ok('sign-in ran out: the page asks once',g.evaluate("!$('login').hidden&&$('split').hidden")); g.fill('#pw','pw'); g.keyboard.press('Enter'); ok('and goes on',until(g,"!$('hosts').hidden",4000)); g.context.close()
    if T('old'):
        g=page(p); login(g); session(g); g.evaluate("()=>{window.infoPatch={version:'0.3.15'};H.ctl.send(JSON.stringify(INFO()))}"); g.wait_for_timeout(200)
        g.evaluate("()=>{rx.ctl.length=0;Panels.open('share');$('clipIn').value='x'.repeat(50000);sendTypedClip()}"); g.wait_for_timeout(300); ok('older PC: text goes in one message',g.evaluate("(m=>m.length===1&&m[0].text.length===50000&&!m[0].more)(rx.ctl.filter(m=>m.cmd==='clip'))"))
        g.evaluate("()=>{rx.ctl.length=0;$('clipIn').value='x'.repeat(90000);sendTypedClip()}"); g.wait_for_timeout(300); ok('older PC: too long is said, not lost','too much text' in g.inner_text('#stoast') and g.evaluate("$('clipIn').value.length")==90000,g.inner_text('#stoast'))
        g.evaluate("()=>{H.file.send(JSON.stringify({ls:'C:\\\\',parent:'drives',entries:[{name:'Users',dir:true,size:0,mod:1}]}));(S.info.version='0.5.0',Panels.open('files'))}"); g.wait_for_timeout(200); g.evaluate("()=>H.file.send(JSON.stringify({ls:'C:\\\\',parent:'drives',entries:[{name:'Users',dir:true,size:0,mod:1}]}))"); g.wait_for_timeout(200); ok('older PC: folder listing works','Users' in g.inner_text('#flist'))
        g.evaluate("""()=>{for(let k=0;k<5;k++)H.file.send(JSON.stringify({ls:'C:\\\\W',parent:'C:\\\\',more:k<4,entries:Array.from({length:900},(_,i)=>({name:'file'+(k*900+i)+'.dll',size:5,mod:1}))}))}"""); g.wait_for_timeout(900); ok('4,500 files listed from parts, first 3,000 shown',g.locator('#flist .frow').count()==3001 and '1,500 more' in g.inner_text('#flist .fnote'),(g.locator('#flist .frow').count(),g.inner_text('#flist')[-90:]))
        g.evaluate("()=>{const t='é😀'.repeat(9000);for(let i=0;i<t.length;i+=9999)H.ctl.send(JSON.stringify({t:'clip',text:t.slice(i,i+9999),more:i+9999<t.length}))}"); g.wait_for_timeout(300); ok('long text from the PC is put together',g.evaluate("S.hostClip==='é😀'.repeat(9000)"),g.evaluate("S.hostClip.length")); 
        ok('no errors',not errs(g),errs(g)); g.context.close()
    if T('rec'):
        g=page(p,accept_downloads=True); login(g); session(g,'{"video":true}'); ok('picture arrives (compatible path)',until(g,"mediaW()>0",8000)); dl=[]; g.on('download',lambda d:dl.append(d))
        rec=g.evaluate("!!window.MediaRecorder"); print('   can record:',rec)
        if rec: g.evaluate("ACT.rec()"); g.wait_for_timeout(2500); ok('recording runs',g.is_visible('#recPill'),g.inner_text('#stoast')); g.evaluate("ACT.rec()"); g.wait_for_timeout(1200); ok('recording saved',len(dl)==1,g.inner_text('#stoast')); 
        if dl: dl[0].save_as('/tmp/nr-rec.bin'); print('  ',dl[0].suggested_filename); import subprocess,shutil; shutil.which('ffprobe') and print('  ',subprocess.run(['ffprobe','-v','error','-show_entries','stream=codec_name,width,height:format=duration','-of','csv=p=0','/tmp/nr-rec.bin'],capture_output=True,text=True).stdout.split())
        if rec: g.evaluate("ACT.rec()")
        g.wait_for_timeout(1200); g.evaluate("onPcState('failed')"); g.wait_for_timeout(1500); rec and ok('recording is kept when the connection drops',len(dl)==2,len(dl)); n=len(dl); until(g,"S.connected",10000); until(g,"mediaW()>0",8000); g.evaluate("ACT.shot()"); g.wait_for_timeout(800); ok('screenshot saved',len(dl)==n+1,(len(dl),g.inner_text('#stoast'))); print('  ',[d.suggested_filename for d in dl]); ok('no errors',not errs(g),errs(g)); g.context.close()
    if T('oldup'):
        g=page(p,accept_downloads=True); dl=[]; g.on('download',lambda d:dl.append(d)); g.add_init_script("delete window.showSaveFilePicker"); g.reload(); login(g); session(g)
        g.evaluate("""()=>{window.saved=[];const n=notify;notify=(m,o)=>{saved.push(m);n(m,o)};window.onHost=(l,d)=>{if(l!=='file'||typeof d!=='string')return;const m=JSON.parse(d);if(m.put)window.cur=m;if(m.end)H.file.send(JSON.stringify({put_ok:'C:/x/'+cur.put,name:cur.put}));if(m.get){if(/bad/.test(m.get)){H.file.send(JSON.stringify({error:'That file is open in another program'}));return}H.file.send(JSON.stringify({meta:'d.bin',size:100000}));H.file.send(new Uint8Array(60000));H.file.send(new Uint8Array(40000));H.file.send(JSON.stringify({end:true}))}};
          uploadFiles([new File(['aaa'],'a.txt'),new File([new Uint8Array(300000)],'b.bin'),new File([],'empty.txt')]);}"""); g.wait_for_timeout(1200); v=g.evaluate("saved"); ok('older PC: three uploads in a row',[x for x in v if x.startswith('Saved')]==['Saved a.txt to their Downloads folder','Saved b.bin to their Downloads folder','Saved empty.txt to their Downloads folder'],v)
        g.evaluate("()=>{saved.length=0;void download('C:\\\\bad','bad',5);void download('C:\\\\d.bin','d.bin',100000)}"); g.wait_for_timeout(1500); ok('older PC: a failed download doesn\'t stop the next',len(dl)==1 and any('open in another' in x for x in g.evaluate('saved')),(len(dl),g.evaluate('saved'))); ok('no errors',not errs(g),errs(g))
    if T('full'):
        g=page(p); login(g); session(g); g.evaluate("void toggleFull()"); ok('fullscreen',until(g,"!!document.fullscreenElement",3000)); g.evaluate("sessionExpired()"); g.wait_for_timeout(600); ok('sign-in ran out in fullscreen: the sign-in screen is really visible',not g.evaluate("!!document.fullscreenElement") and g.is_visible('#pw')); login(g); g.evaluate("()=>{tfaCodes(['A','B']);if(!$('gen').open)$('gen').showModal()}"); g.wait_for_timeout(100); g.keyboard.press('Escape'); g.wait_for_timeout(200); ok('Escape doesn\'t throw recovery codes away',g.evaluate("$('gen').open")); g.click('text=I saved them'); ok('the button closes them',not g.evaluate("$('gen').open")); g.evaluate("addedPc('x','y')"); g.keyboard.press('Escape'); g.wait_for_timeout(200); ok('other windows still close with Escape',not g.evaluate("$('gen').open")); ok('no errors',not errs(g),errs(g))
    if T('ptr'):
        import base64,io; from PIL import Image,ImageDraw
        im=Image.new('RGBA',(240,240),(255,0,0,255)); ImageDraw.Draw(im).ellipse((20,20,220,220),fill=(0,255,0,255)); b=io.BytesIO(); im.save(b,'PNG')
        g=page(p); login(g); session(g,'{"video":true}'); until(g,"mediaW()>0",8000); g.evaluate("p=>H.ctl.send(JSON.stringify({t:'shape',id:'big',w:240,h:240,hx:5,hy:5,png:p}))",base64.b64encode(b.getvalue()).decode()); g.wait_for_timeout(500); g.evaluate("()=>{S.lastLocalMove=-9999;S.lastSent=null;const d=new DataView(new ArrayBuffer(6));d.setUint8(0,0x81);d.setUint16(1,30000,true);d.setUint16(3,30000,true);d.setUint8(5,1);H.input.send(d.buffer)}"); g.wait_for_timeout(500); ok('an enlarged pointer is shown',g.evaluate("!rcur.hidden&&rcur.naturalWidth===240"),g.evaluate("[rcur.hidden,rcur.naturalWidth,S.shape?.w]")); ok('no errors',not errs(g),errs(g))
        # shapes the page has had come by name only, and along with the position on the way that doesn't wait
        r=g.evaluate("""async()=>{const A='00000000000000a1',B='00000000000000b2',px=btoa(String.fromCharCode(...new Uint8Array(16).fill(255))),out=[],ctl0=S.ctl.send; let asked=0;
          S.ctl.send=function(m){if(String(m).includes('shape?'))asked++;return ctl0.call(this,m)};
          const full=(id,hx)=>H.ctl.send(JSON.stringify({t:'shape',id,w:2,h:2,hx,hy:0,rgba:px})),name=id=>H.ctl.send(JSON.stringify({t:'shape',id})),pos=id=>{const d=new DataView(new ArrayBuffer(14));d.setUint8(0,0x81);d.setUint16(1,9000,true);d.setUint16(3,9000,true);d.setUint8(5,1);d.setBigUint64(6,BigInt('0x'+id));H.input.send(d.buffer)};
          full(A,0);await sleep(150);full(B,1);await sleep(150);out.push(S.shape.hx);name(A);await sleep(150);out.push(S.shape.hx);pos(B);await sleep(150);out.push(S.shape.hx,MEDIA.style.cursor.includes(') 1 0'),asked);
          pos('00000000000000c3');await sleep(150);out.push(S.shape.hx,asked);name('00000000000000c3');await sleep(150);out.push(S.shape.hx,asked);S.ctl.send=ctl0;return out}""")
        ok('pointer shapes by name: both ways, and one it lacks is asked for',r==[1,0,1,True,0,1,0,1,1],r); ok('no errors',not errs(g),errs(g))
    done()
