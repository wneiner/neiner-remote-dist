# Clicks "Update now" on an old PC and watches it become a new one. See old.ps1.
import sys,os,time,io,base64,subprocess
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
    seen=[]; n=0; end=False; asked=dark=0
    while time.time()-t0<240:
        st=g.evaluate("[$('updT').textContent,Upd.step,$('updMsg').textContent,S.connected,S.info?.version,S.info?.secure,S.info?.desktop]")
        if not seen or seen[-1][1]!=st: seen.append((round(time.time()-t0,1),st)); print('  ',seen[-1],flush=True)
        q='consent.exe' in subprocess.run(['tasklist','/fi','imagename eq consent.exe'],capture_output=True,text=True).stdout
        if q: asked=abs(asked)+1; dark+=bool(st[5])
        if q and asked==1: print('   Windows asks',round(time.time()-t0,1),flush=True)
        if q and asked in (1,6,14): shot(g,f'page while Windows asks, look {asked}')
        if asked and not q and asked>0: print('   answered',round(time.time()-t0,1),flush=True); asked=-asked
        if st[1]==3 and n<8: n+=1; pic(f'their screen {n}'); shot(g,f'page {n}')
        if 'up to date' in st[0]: end=True; break
        g.wait_for_timeout(250)
    ok(f'one click later it runs the new version, after {time.time()-t0:.0f} s',end,seen[-1]); g.wait_for_timeout(1500); shot(g,'at the end'); pic('their screen at the end')
    ok('Windows did ask, and Yes was pressed from here',asked!=0); print('   seen on the dark screen:',dark)
    ok('and the session is back, with a picture',until(g,"S.connected&&mediaW()>0",20000)); ok('no script errors',not errs(g),errs(g)); g.evaluate("disconnect()"); g.wait_for_timeout(1000); done()
