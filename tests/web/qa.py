# Helpers: a real Chrome, and a pretend PC that lives inside the page.
import sys,time,json,re,os; sys.path.insert(0,os.path.dirname(__file__)); import seed
from playwright.sync_api import sync_playwright
ROOT=os.path.abspath(os.path.join(os.path.dirname(__file__),'..','..'))+'/'
U='http://localhost:8790/'
P=F=0
def ok(n,c,x=''):
    global P,F
    if c: P+=1
    else: F+=1
    print(('PASS ' if c else 'FAIL ')+n+('' if c else '   '+str(x)[:1200]),flush=True)
def done(): print(f'\n{P} pass, {F} fail'); sys.stdout.flush(); import os; os._exit(1 if F else 0)
_b={}; BROWSER=os.environ.get('BROWSER','chrome') # chrome, msedge, firefox or webkit
CDP=BROWSER in ('chrome','msedge') # only these can be steered from below
# A phone has no mouse: without this the styles for fingers would never be tested.
FINGER='--blink-settings=primaryPointerType=2,availablePointerTypes=2,primaryHoverType=1,availableHoverTypes=1'
def launch(p,touch=False):
    if BROWSER=='firefox': return p.firefox.launch(headless=not os.environ.get('HEADED'),firefox_user_prefs={'media.autoplay.default':0,'media.peerconnection.ice.obfuscate_host_addresses':False,'dom.events.testing.asyncClipboard':True})
    if BROWSER=='webkit': return p.webkit.launch()
    where={'executable_path':'/usr/bin/google-chrome'} if os.path.exists('/usr/bin/google-chrome') and BROWSER=='chrome' else {'channel':BROWSER}
    return p.chromium.launch(**where,headless=not os.environ.get('HEADED'),args=['--js-flags=--expose-gc','--enable-precise-memory-info','--autoplay-policy=no-user-gesture-required']+([FINGER] if touch else []))
def ctx(p,w=1100,h=800,touch=False,**k):
    if touch not in _b: _b[touch]=launch(p,touch)
    if BROWSER!='firefox': k['is_mobile']=touch
    return _b[touch].new_context(viewport={'width':w,'height':h},device_scale_factor=2 if touch else 1,has_touch=touch,**k)
def page(p,w=1100,h=800,touch=False,url=None,init=None,go=True,**k):
    c=ctx(p,w,h,touch,**k)
    if init: c.add_init_script(init)
    g=c.new_page(); g.errs=[]
    g.on('pageerror',lambda e:g.errs.append('PAGEERROR '+str(e)+'  '+' < '.join(l.strip()[-90:] for l in (getattr(e,'stack',None) or '').splitlines()[:7] if l.strip() and str(e) not in l))); g.on('console',lambda m:m.type=='error' and g.errs.append(m.text))
    if go: g.goto(url or U)
    return g
def login(g,wait=True):
    g.fill('#pw','pw'); g.keyboard.press('Enter')
    if wait: g.wait_for_selector('.host')
def until(g,js,ms=8000):
    end=time.time()+ms/1000
    while time.time()<end:
        try:
            if g.evaluate(js): return True
        except Exception as e: last=e
        g.wait_for_timeout(50)
    return False
HARMLESS=('ERR_','ICE failed','Failed to load resource','Viewport argument key','is not focusable','through RTCDataChannel') # Safari doesn't know one viewport word and says so; a random Enter on a form that is just closing; a last word on a line being cut
def errs(g): return [e for e in g.errs if not any(h in e for h in HARMLESS)]
HOST=r'''async(o={})=>{ // plays the PC inside the page: answers through a faked api()
 const real=api; iceGot=null; window.__real=real; window.log=[]; window.mail=[]; window.netDown=false; window.hostUp=true; window.rx={ctl:[],keys:[],input:[],file:[]}; window.H={}; let hpc=null; const every=[];
 const offer=async(restart)=>{const of=await hpc.createOffer(restart?{iceRestart:true}:{});await hpc.setLocalDescription(of);await new Promise(r=>{setTimeout(r,800);if(hpc.iceGatheringState==='complete')r();else hpc.onicegatheringstatechange=()=>hpc.iceGatheringState==='complete'&&r()});let sdp=hpc.localDescription.sdp;if(o.late)sdp=sdp.replace(/a=candidate:.*\r\n/g,'').replace(/a=end-of-candidates\r\n/g,'');mail.push({data:{type:'offer',sdp:o.sdp?o.sdp(sdp):sdp}})};
 window.reoffer=()=>offer(true); window.killHost=()=>{hpc?.close()};
 const INFO=()=>Object.assign({t:'info',name:'PC',version:VERSION,monitors:[{i:0,name:'1',x:0,y:0,w:1920,h:1080,primary:true},{i:1,name:'2',x:1920,y:0,w:1280,h:1024}],monitor:0,settings:{fps:60,kbps:20000,maxw:0,maxh:0,monitor:0,audio:true},w:1920,h:1080,outw:1920,outh:1080,encoder:'x',hw:true,viewers:1,user:'mom',blocked:false,secure:false},window.infoPatch||{}); window.INFO=INFO;
 api=async(p,b,sig)=>{ if(!/ice$|client\//.test(p))return real(p,b,sig); if(netDown)throw Object.assign(new Error(NET_MSG),{code:'net'});
  if(p==='/api/ice')return{iceServers:o.ice||[]};
  if(p==='/api/client/connect'){log.push('connect');if(!hostUp)throw Object.assign(new Error('offline'),{status:409});hpc=new RTCPeerConnection();window.hpc=hpc;every.push(hpc);if(o.late)hpc.onicecandidate=e=>{if(e.candidate){const c={data:{type:'cand',cs:[e.candidate.toJSON()]}};mail.push(c);setTimeout(()=>mail.push({data:{type:'cand',c:e.candidate.toJSON()}}),1000)}};
   for(const l of ['ctl','input','keys','file','sharp']){const c=hpc.createDataChannel(l,l==='input'?{ordered:false,maxRetransmits:0}:{});c.binaryType='arraybuffer';H[l]=c;c.onmessage=e=>{(rx[l]||(rx[l]=[])).push(typeof e.data==='string'?JSON.parse(e.data):[...new Uint8Array(e.data)]);window.onHost?.(l,e.data)}}
   H.ctl.onopen=()=>{if(H.ctl.readyState==='open')H.ctl.send(JSON.stringify(INFO()))};
   if(o.video){const cv=document.createElement('canvas');cv.width=1280;cv.height=720;const g=cv.getContext('2d');let i=0;const t=setInterval(()=>{g.fillStyle='hsl('+(i++*7%360)+' 60% 40%)';g.fillRect(0,0,1280,720);g.fillStyle='#fff';g.font='80px sans-serif';g.fillText('Mom PC '+i,80,200)},50);hpc.addEventListener('connectionstatechange',()=>['closed','failed'].includes(hpc.connectionState)&&clearInterval(t));hpc.addTrack(cv.captureStream(20).getVideoTracks()[0])}
   await offer();return{sid:'s',sidTok:'t'}}
  if(p==='/api/client/send'){if(b.bye){log.push('bye');const c=hpc;setTimeout(()=>c?.close(),50);return{ok:true}}if(b.data?.type==='answer'){log.push('answer');await hpc.setRemoteDescription(b.data)}else if(b.data?.type==='cand'&&hpc.remoteDescription)await hpc.addIceCandidate(b.data.c).catch(()=>{});return{ok:true}}
  if(p==='/api/client/poll'){for(let i=0;i<20&&!mail.length;i++){await sleep(100);if(sig?.aborted)throw Object.assign(new Error('x'),{name:'AbortError'})}return{msgs:mail.splice(0)}} };
}'''
def session(g,opts='{}',name='wtbpc'):
    g.evaluate('('+HOST+')('+opts+')'); g.evaluate("n=>{startSession({id:'a1',name:n})}",name)
    return until(g,"S.connected&&S.ctl?.readyState==='open'&&!!S.info",15000)
