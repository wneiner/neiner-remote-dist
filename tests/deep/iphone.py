# Real Mobile Safari in Apple's iPhone simulator, on the real page with a pretend PC inside it.
import subprocess,json,time,sys,os,re
sys.path.insert(0,os.path.join(os.path.dirname(__file__),'..','web'))
W=os.path.join(os.path.dirname(__file__),'..','web'); srv=subprocess.Popen(['node','srv.mjs'],cwd=W); time.sleep(4)
import seed,fakepc
HOST=re.search(r"HOST=r'''(.*?)'''",open(W+'/qa.py').read(),re.S).group(1)
P=F=0
def ok(n,c,x=''):
    global P,F
    if c: P+=1
    else: F+=1
    print(('PASS ' if c else 'FAIL ')+n+('' if c else '   '+str(x)[:900]),flush=True)
sh=lambda *a: subprocess.run(a,capture_output=True,text=True).stdout
devs=[(rt,d) for rt,ds in json.loads(sh('xcrun','simctl','list','devices','available','-j'))['devices'].items() if 'iOS' in rt for d in ds if d['name'].startswith('iPhone')]
devs.sort(key=lambda x:[int(n) for n in re.findall(r'\d+',x[0])]); rt,dev=devs[-1]; UD=dev['udid']; print('device',dev['name'],rt)
sh('xcrun','simctl','boot',UD); print(sh('xcrun','simctl','bootstatus',UD,'-b')[-200:]); subprocess.run(['sudo','safaridriver','--enable'])
from selenium import webdriver; from selenium.webdriver.safari.options import Options; from selenium.webdriver.common.by import By; from selenium.webdriver.common.actions.action_builder import ActionBuilder; from selenium.webdriver.common.actions.pointer_input import PointerInput; from selenium.webdriver.common.actions import interaction
# Safari greets a new phone with a tip that lies over the page and takes the taps: let it have that out first
sh('xcrun','simctl','openurl',UD,'http://localhost:8790/'); time.sleep(40); sh('xcrun','simctl','terminate',UD,'com.apple.mobilesafari'); time.sleep(3)
o=Options(); o.set_capability('platformName','iOS'); o.set_capability('safari:useSimulator',True); o.set_capability('safari:deviceUDID',UD)
for i in range(4): # the first start of a simulator can take longer than the driver waits, or lose the browser right away
    try:
        d=webdriver.Safari(options=o); d.set_script_timeout(30); d.get('http://localhost:8790/'); time.sleep(5); assert 'neiner' in d.title.lower(),d.title; break
    except Exception as e:
        print('   no browser yet:',repr(e)[:200],flush=True)
        try: d.quit()
        except Exception: pass
        time.sleep(20)
def pic(n): # small, and into the log: that's the one place it can be looked at from anywhere
    f=f'ios-{n}.png'; sh('xcrun','simctl','io',UD,'screenshot',f); from PIL import Image; import io,base64
    try: im=Image.open(f).convert('RGB'); im.thumbnail((430,940)); b=io.BytesIO(); im.save(b,'JPEG',quality=70); print(f'===JPG {n}\n'+base64.b64encode(b.getvalue()).decode()+'\n===END',flush=True)
    except Exception as e: print('   no picture',n,e)
js=lambda s,*a: d.execute_script('return ('+s+')',*a)
def run(s): return d.execute_async_script("const cb=arguments[arguments.length-1];(async()=>{"+s+"})().then(x=>cb(x??null),e=>cb('ERR '+(e.stack||e)))")
def until(s,ms=10000):
    e=time.time()+ms/1000
    while time.time()<e:
        try:
            if js(s): return True
        except Exception: pass
        time.sleep(.1)
    return False
def tap(css=None,xy=None):
    if css: r=js("(e=>{e.scrollIntoView({block:'center'});const r=e.getBoundingClientRect();return [r.left+r.width/2,r.top+r.height/2]})(document.querySelector(arguments[0]))",css); xy=r
    a=ActionBuilder(d,mouse=PointerInput(interaction.POINTER_TOUCH,'f')); a.pointer_action.move_to_location(int(xy[0]),int(xy[1])); a.pointer_action.pointer_down(); a.pointer_action.pause(.05); a.pointer_action.pointer_up(); a.perform()
try:
    seed.seed(); pc=fakepc.PC(); time.sleep(1); print(d.capabilities.get('browserVersion'),js('navigator.userAgent'))
    d.get('http://localhost:8790/'); run("window.errs=[];addEventListener('error',e=>errs.push(e.message));addEventListener('unhandledrejection',e=>errs.push(String(e.reason)))"); time.sleep(1); pic('1signin')
    js("(e=>{e.focus();e.value='pw';e.dispatchEvent(new Event('input',{bubbles:true}));return 1})($('pw'))"); js("$('pw').form.requestSubmit()"); ok('signs in',until("!!document.querySelector('.host')",45000),js("document.body.innerText.slice(0,300)")); time.sleep(1); pic('2list')
    ok('nothing sticks out sideways',js('document.documentElement.scrollWidth<=innerWidth+1'),js('[document.documentElement.scrollWidth,innerWidth]')); ok('knows it is a phone',js('touchOnly'))
    tap("[data-fid='m:a1']"); real=until("$('mgDlg')?.open",6000); print('   a tap by finger works here:',real); real or js("document.querySelector(\"[data-fid='m:a1']\").click()"); ok('Manage opens',until("$('mgDlg')?.open",30000)); until("!!document.querySelector('.graph')"); pic('3checkup'); ok('the dialog fits',js("(r=>r.left>=0&&r.right<=innerWidth+1)($('mgDlg').getBoundingClientRect())"))
    real and tap('#mgt-programs') or js("$('mgt-programs').click()"); ok('the program list shows',until("!!document.querySelector('.progs tbody tr')")); pic('4programs'); js("closeAllDialogs()")
    js("$('addpc').click()"); time.sleep(.6); pic('5add'); js("(e=>{e.focus();e.value='Mom PC';e.dispatchEvent(new Event('input',{bubbles:true}));return 1})($('addpcName'))"); js("$('addpcLink').click()"); ok('makes a link to send',until("$('gen').open")); time.sleep(.4); pic('6link'); js("closeAllDialogs()"); js("$('alerts').open=true"); js("$('alerts').scrollIntoView()"); time.sleep(.5); pic('7alerts'); print('   alerts say:',js("$('alertState').textContent"))
    # a session
    r=run('await ('+HOST+")({video:1}); startSession({id:'a1',name:'wtbpc'}); return 1"); t0=time.time(); ok('connects to a PC',until("S.connected&&S.ctl?.readyState==='open'&&!!S.info",60000),js("[S.connected,S.ctl?.readyState,!!S.info,log.join(),S.pc?.connectionState,S.pc?.iceConnectionState,$('ovText').textContent]")); print('   after',round(time.time()-t0,1),'s;',js("log.join()"),flush=True); time.sleep(2); js("closeAllDialogs()"); time.sleep(.5); pic('8session')
    ok('the picture plays',until("mediaW()>0&&(MEDIA===vcanvas||video.currentTime>0.3)"),js("[MEDIA===vcanvas,video.readyState,video.paused,video.videoWidth,video.currentTime,window.VideoDecoder?1:0]"))
    n=js("rx.input.length+rx.ctl.length+rx.keys.length"); b=js("(r=>[r.left+r.width/2,r.top+r.height/2])(MEDIA.getBoundingClientRect())"); tap(xy=b); time.sleep(.7); ok('a tap on the picture reaches the PC',js("rx.input.length+rx.ctl.length+rx.keys.length")>n,js("[rx.input.length,rx.keys.length]")); print('   sent',js("JSON.stringify([rx.input.slice(-4),rx.keys.slice(-4)])"))
    js("openBar()"); time.sleep(.5); pic('9bar'); 
    for n in ('tools','share','settings'): js(f"Panels.open('{n}')"); time.sleep(.5); pic('p-'+n); n=='tools' and (time.sleep(6),pic('p-tools-6s-later')); ok(n+' fits',js("[...document.querySelectorAll('.panel,.sheet[open]')].filter(e=>e.offsetWidth).every(e=>{const r=e.getBoundingClientRect();return r.left>=-1&&r.right<=innerWidth+1})"))
    js("Panels.closeAll()"); ok('the terminal can be loaded',run("await Term.ps(); return typeof XT.Terminal")=='function'); ok('no script errors',js('errs')==[],js('errs')); js("disconnect()"); ok('and back to the list',until("!inSession"))
except Exception as e:
    import traceback; ok('the run itself',False,repr(e)+str(getattr(e,'msg',''))+' | '.join(f'{f.lineno}: {f.line[:90]}' for f in traceback.extract_tb(e.__traceback__) if 'iphone' in f.filename)); pic('error')
print(f'\n{P} pass, {F} fail'); 
try: d.quit()
except Exception: pass
srv.kill(); os._exit(1 if F else 0)
