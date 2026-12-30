# What the dashboard says about a PC that is gone, and about a picture that doesn't come.
from qa import *
seed.seed(); now=int(time.time()*1000)
def host(i,n,info,ago=3600000): seed.sql("INSERT INTO hosts (id,name,info,last_seen,ip) VALUES ('%s','%s','%s',%d,'9') ON CONFLICT(id) DO UPDATE SET info=excluded.info,last_seen=excluded.last_seen RETURNING id"%(i,n,json.dumps(info),now-ago))
for i,b in enumerate(['sleep','off','stopped','defender','gone',None,'<b>','constructor',5]): host('g%d'%i,'Gone %d'%i,{'version':'0.6.3',**({'bye':b} if b is not None else {})})
with sync_playwright() as p:
    for w,h,touch in [(1280,800,False),(360,740,True)]:
        g=page(p,w,h,touch=touch); login(g); until(g,"allHosts.length>8"); T=lambda n:g.evaluate("n=>hostSub(allHosts.find(h=>h.id===n))",n)
        ok('says why, when the PC said so',[T('g%d'%i).split(',')[0] for i in range(5)]==['Asleep','Turned off','neiner//remote was stopped there','Windows Defender removed neiner//remote there','neiner//remote is gone from that PC'],[T('g%d'%i) for i in range(5)])
        ok('and guesses nothing when it did not',all(T('g%d'%i).startswith('No contact, last seen') for i in (5,6,7,8)),[T('g%d'%i) for i in (5,6,7,8)])
        ok('no page says a PC is turned off that only went quiet','turned off' not in g.evaluate("offlineReason('Gone 5')") and 'antivirus' in g.evaluate("offlineReason('Gone 5')"))
        ok('a tile is only named where it has the answer',all(('Its tile says' in g.evaluate("offlineReason('Gone %d')"%i))==(g.locator("[data-fid='gone:g%d']"%i).count()==1) for i in range(9)) and 'by itself within' in g.evaluate("offlineReason('Gone 2')"))
        g.click("[data-fid='gone:g3']"); g.wait_for_timeout(200); t=g.inner_text('#ask'); ok('what to do about Defender','Add-MpPreference -ExclusionPath "$env:ProgramFiles\\NeinerRemote"' in t and 'administrator' in t,t)
        b=g.locator('#ask').bounding_box(); ok('   fits the screen',b['x']>=0 and b['x']+b['width']<=w and b['y']>=0 and b['y']+b['height']<=h,b); g.screenshot(path=f'/tmp/qa/gone{w}.png')
        g.evaluate("navigator.clipboard.writeText=async(t)=>{window.CP=t}"); g.click('#askYes'); ok('   the command can be copied',until(g,"window.CP==='Add-MpPreference -ExclusionPath \"$env:ProgramFiles\\\\NeinerRemote\"'"),g.evaluate("window.CP"))
        g.wait_for_timeout(300); g.click("[data-fid='gone:g4']"); g.wait_for_timeout(200); ok('gone for another reason: no command','Add-Mp' not in g.inner_text('#ask')); g.keyboard.press('Escape'); g.screenshot(path=f'/tmp/qa/tiles{w}.png',full_page=True)
        ok('no errors',not errs(g),errs(g)[:3]); g.context.close()
    # a picture that doesn't come
    g=page(p,412,860,touch=True); login(g); ok('connected without a picture',session(g,'{video:false}')); g.evaluate("document.querySelector('dialog[open]')?.close()")
    ok('says so instead of staying black',until(g,"!$('stoast').hidden&&/no picture from/.test($('stoast').textContent)",12000),g.evaluate("$('stoast').textContent")); ok('   and writes it down',g.evaluate("Log.cur.ev.some(e=>/no picture/.test(e.m))&&Log.cur.issues>0"),g.evaluate("Log.cur"))
    g.screenshot(path='/tmp/qa/nopic.png'); ok('   once',g.evaluate("Log.cur.ev.filter(e=>/no picture/.test(e.m)).length")==1)
    g.click('#stoast .linkbtn'); ok('   and leads to the screen test',until(g,"$('mgDlg').open&&/Screen test/.test($('mgDlg').innerText)",4000),g.evaluate("document.querySelector('dialog[open]')?.id"))
    g.keyboard.press('Escape'); g.wait_for_timeout(300); ok('connected with a picture',session(g,'{video:true}')); g.wait_for_timeout(9000); ok('   nothing is said then',g.evaluate("!Log.cur.ev.some(e=>/no picture/.test(e.m))"),g.evaluate("Log.cur&&Log.cur.ev"))
    ok('no errors',not errs(g),errs(g)[:3])
done()
