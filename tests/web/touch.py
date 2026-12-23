# Fingers, the on-screen keyboard and turning the phone.
from qa import *
seed.seed()
with sync_playwright() as p:
    g=page(p,390,844,True); login(g); ok('session',session(g,'{"video":true}')); g.wait_for_timeout(500); g.evaluate("closeAllDialogs()"); until(g,"mediaW()>0",8000); g.wait_for_timeout(300); g.evaluate("closeBar()")
    c=g.context.new_cdp_session(g)
    def t(kind,*pts): c.send('Input.dispatchTouchEvent',{'type':kind,'touchPoints':[{'x':x,'y':y,'id':i} for i,(x,y) in enumerate(pts)]}); g.wait_for_timeout(25)
    def got(): g.wait_for_timeout(120); return g.evaluate("()=>{const r=rx.keys.concat();rx.keys.length=0;return r}")
    btn=lambda r:[(m[1],m[2]) for m in r if m[0]==3]
    got()
    t('touchStart',(200,400)); t('touchEnd'); ok('tap: left click',btn(got())==[(0,1),(0,0)])
    t('touchStart',(150,400),(250,400)); t('touchEnd'); r=btn(got()); ok('two-finger tap: right click',r==[(2,1),(2,0)],r)
    t('touchStart',(150,400),(250,400)); [t('touchMove',(150,400+k*12),(250,400+k*12)) for k in range(1,8)]; t('touchEnd'); r=got(); ok('two-finger drag: scrolls, no click',any(m[0]==4 for m in r) and not btn(r),r[:4])
    t('touchStart',(200,400)); g.wait_for_timeout(520); t('touchMove',(230,430)); t('touchMove',(250,450)); t('touchEnd'); r=btn(got()); ok('hold and drag: button down, then up',r==[(0,1),(0,0)],r)
    t('touchStart',(200,400)); g.wait_for_timeout(520); t('touchMove',(230,430)); t('touchCancel'); r=btn(got()); ok('a drag the phone interrupts lets go',r==[(0,1),(0,0)],r)
    t('touchStart',(200,400)); g.wait_for_timeout(520); t('touchStart',(200,400),(300,500)); t('touchEnd'); r=btn(got()); ok('a second finger during a drag lets go',r.count((0,1))==r.count((0,0)),r)
    t('touchStart',(150,400),(250,400)); [t('touchMove',(150-k*9,400),(250+k*9,400)) for k in range(1,9)]; t('touchEnd'); ok('pinch: zooms in',g.evaluate("zoom.s")>1.5,g.evaluate("zoom.s")); ok('   and clicks nothing',not btn(got()))
    g.evaluate("setRemote([0,0])"); [ (t('touchStart',(300,600)),[t('touchMove',(300-k*25,600-k*40)) for k in range(1,8)],t('touchEnd')) for _ in range(3)]; ok('the zoomed picture follows the pointer into the corner',g.evaluate("(()=>{const{cr}=layout();const x=(cr.x+remotePos.x*cr.w)*zoom.s+zoom.x,y=(cr.y+remotePos.y*cr.h)*zoom.s+zoom.y;return x>=0&&x<=innerWidth&&y>=0&&y<=innerHeight})()"),g.evaluate("[remotePos,zoom]")); got()
    t('touchStart',(150,400),(250,400)); t('touchEnd'); t('touchStart',(150,400),(250,400)); t('touchEnd'); g.wait_for_timeout(400); r=btn(got()); ok('two-finger double tap: zoom back, no right click',g.evaluate("zoom.s")==1 and not r,(g.evaluate("zoom.s"),r))
    t('touchStart',(120,400),(200,400),(280,400)); t('touchEnd'); g.wait_for_timeout(100); ok('three-finger tap: toolbar',g.evaluate("S.barOpen")); t('touchStart',(200,700)); t('touchEnd'); ok('a tap beside it closes it and isn\'t a click',not g.evaluate("S.barOpen") and not btn(got()))
    # direct tap lands where the finger is, whatever the scale, also after turning the phone
    g.evaluate("Prefs.set('touch','direct')")
    for w,h in [(390,844),(844,390)]:
        g.set_viewport_size({'width':w,'height':h}); g.wait_for_timeout(300)
        for fit in ['contain','fill','none']:
            g.evaluate("f=>Prefs.set('fit',f)",fit); g.wait_for_timeout(100); r=g.evaluate("(()=>{const{cr}=layout();const x=Math.max(cr.x+cr.w*.5,5),y=cr.y+cr.h*.5;return [x,y,cr.w,cr.h]})()"); got(); t('touchStart',(r[0],r[1])); t('touchEnd'); m=[x for x in got() if x[0]==3 and x[2]==1]; pos=[(m[0][4]+m[0][5]*256)/65535,(m[0][6]+m[0][7]*256)/65535] if m else None
            ok(f'direct tap at {w}x{h}, {fit}: hits the middle',bool(pos) and abs(pos[0]-.5)<.01 and abs(pos[1]-.5)<.01,(pos,r))
    g.evaluate("()=>{Prefs.set('touch','trackpad');Prefs.set('fit','contain')}"); g.set_viewport_size({'width':390,'height':844})
    # on-screen keyboard
    g.evaluate("toggleKbd()"); g.wait_for_timeout(150); ok('keyboard row opens',g.is_visible('#xkeys')); got(); txt=lambda r:bytes(b for m in r if m[0]==6 for b in m[1:]).decode(); keys=lambda r:[(m[1],m[2]+m[3]*256) for m in r if m[0]==5]
    g.keyboard.insert_text('Hello é 😀'); r=got(); ok('typed text arrives',txt(r)=='Hello é 😀',txt(r))
    g.keyboard.press('Backspace'); r=got(); ok('one backspace for one emoji',keys(r)==[(1,14),(0,14)],r); g.keyboard.insert_text('😀'); got(); g.evaluate("()=>{kbd.value=kbd.value.replace('😀','😁');kbd.dispatchEvent(new InputEvent('input',{inputType:'insertReplacementText'}))}"); r=got(); ok('an emoji swapped for another',keys(r)==[(1,14),(0,14)] and bytes(b for m in r if m[0]==6 for b in m[1:])=='😁'.encode(),r)
    c.send('Input.imeSetComposition',{'text':'wor','selectionStart':3,'selectionEnd':3}); c.send('Input.imeSetComposition',{'text':'word','selectionStart':4,'selectionEnd':4}); c.send('Input.insertText',{'text':'world'}); r=got(); n=0; out=''
    for m in r:
        if m[0]==6: out+=bytes(m[1:]).decode()
        elif m[0]==5 and m[1]==1 and m[2]==14: out=out[:-1]
    ok('a word the keyboard corrects while typing comes out right',out=='world',(out,r))
    g.keyboard.press('Enter'); ok('Enter arrives',(1,28) in keys(got())); g.click('#xkeys [data-mod=ctrl]'); g.keyboard.insert_text('c'); r=keys(got()); ok('Ctrl, then c: Ctrl+C, and Ctrl lets go',r==[(1,29),(1,46),(0,46),(0,29)],r); g.keyboard.insert_text('c'); ok('the next letter is plain',txt(got())=='c')
    g.keyboard.insert_text('line one\nline two'); r=got(); ok('pasted lines: text and Enter',txt(r)=='line oneline two' and (1,28) in keys(r),r)
    h=page(p,390,844,True); login(h); h.wait_for_timeout(300); c=h.context.new_cdp_session(h); at=h.evaluate("()=>{const e=document.querySelector(\"[data-fid^='m:']\");e.scrollIntoView({block:'center'});const r=e.getBoundingClientRect();return[r.left+r.width/2,r.top+r.height/2]}")
    def f(kind,*pts): c.send('Input.dispatchTouchEvent',{'type':kind,'touchPoints':[{'x':x,'y':y,'id':0} for x,y in pts]}); h.wait_for_timeout(25)
    f('touchStart',at); h.wait_for_timeout(700); ok('holding a button shows what it does',h.is_visible('#tip')); h.evaluate("document.querySelector(\"[data-fid^='m:']\").click()"); ok('   a click from a keyboard or a screen reader still counts',until(h,"$('mgDlg')?.open",2000)); h.evaluate("closeAllDialogs()"); f('touchEnd'); h.wait_for_timeout(900); ok('   letting go opens nothing',not h.evaluate("!!$('mgDlg')?.open"))
    f('touchStart',at); f('touchEnd'); ok('   and the next tap works',until(h,"$('mgDlg')?.open",2000)); ok('   its text can\'t be selected by holding',h.evaluate("getComputedStyle(document.querySelector('.btn')).userSelect==='none'")); ok('   no script errors',not errs(h),errs(h)); h.context.close()
    g.evaluate("kbd.blur()"); ok('no key or button left down',g.evaluate("down.size===0&&S.btnDown.size===0&&Kb.mods.size===0")); ok('no errors',not errs(g),errs(g)); done()
