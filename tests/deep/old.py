# Clicks "Update now" on an old PC and watches it become a new one. See old.ps1.
import sys,os,time,io,base64,ctypes
sys.path.insert(0,os.path.join(os.path.dirname(__file__),'..','web')); import qa; from qa import *
from PIL import ImageGrab
qa.U=U=os.environ['NR_URL']
def pic(name,im=None):
    try: im=(im or ImageGrab.grab()).convert('RGB')
    except Exception as e: print('   no picture',name,e); return
    im.thumbnail((640,640)); b=io.BytesIO(); im.save(b,'JPEG',quality=55); print(f'===JPG {name}\n'+base64.b64encode(b.getvalue()).decode()+'\n===END',flush=True)
def shot(g,name):
    from PIL import Image; pic(name,Image.open(io.BytesIO(g.screenshot())))
with sync_playwright() as p:
    g=page(p,1100,800,url=U); login(g); ok('the tile offers it',until(g,"$$('.note .linkbtn').some(b=>b.textContent==='Update now')",20000),g.inner_text('#hostlist')); g.click('.note .linkbtn'); g.wait_for_timeout(300); g.click('#askYes'); t0=time.time()
    seen=[]; n=0; end=False
    while time.time()-t0<240:
        st=g.evaluate("[$('updT').textContent,Upd.step,$('updMsg').textContent,S.connected,S.info?.version,S.info?.secure,S.info?.desktop]")
        if not seen or seen[-1][1]!=st: seen.append((round(time.time()-t0,1),st)); print('  ',seen[-1],flush=True)
        if st[1]==3 and n<4 and time.time()-t0>n*4+6: n+=1; pic(f'their screen {n}'); shot(g,f'page {n}')
        if 'up to date' in st[0]: end=True; break
        g.wait_for_timeout(400)
    ok(f'one click later it runs the new version, after {time.time()-t0:.0f} s',end,seen[-1]); g.wait_for_timeout(1500); shot(g,'at the end'); pic('their screen at the end')
    ok('and the session is back, with a picture',until(g,"S.connected&&mediaW()>0",20000)); ok('no script errors',not errs(g),errs(g)); g.evaluate("disconnect()"); g.wait_for_timeout(1000); done()
