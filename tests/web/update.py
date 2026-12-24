# A PC on which a new version didn't work: what the dashboard says, and "Find out why".
from qa import *; import fakepc
seed.seed()
WHY="""== Windows
22:42:15 Service Control Manager 7000: The neiner//remote Host service failed to start due to the following error: An Application Control policy has blocked this file.
== service.log
2026/12/23 22:42:13.100000 service: restarting into the updated build
== watchdog.log
2026-12-23T22:50:02 update 0.4.0 -> 0.4.1 never checked in; rolling back
== Protection
service: Some Endpoint Agent"""
class PC(fakepc.PC):
    said=WHY
    def answer(s,c,a):
        if c=='run': s.arg=a; return True,s.said
        return super().answer(c,a)
pc=PC('a1','Garage PC',version='0.4.0',rolledBack='rolled back 0.4.0 -> 0.4.1 at 2026-12-23T22:50:04')
with sync_playwright() as p:
    for w,h,phone in ((1180,820,False),(390,844,True)):
        t='phone: ' if phone else ''; g=page(p,w,h,phone); login(g); g.evaluate("publishedVer='0.4.1'"); g.evaluate("void loadHosts()"); card="[...document.querySelectorAll('.host')].find(x=>/Garage PC/.test(x.innerText)).innerText"
        ok(t+'says that the version did not start and what it did',until(g,card+".includes(\"Version 0.4.1 didn't start on this PC, so it went back to 0.4.0 by itself.\")",20000),g.evaluate(card)); ok(t+'   and does not promise the same update','on its own soon' not in g.evaluate(card),g.evaluate(card))
        b=g.locator('button[aria-label="Find out why Garage PC didn\'t update"]'); b.click(); ok(t+'finds out why with one click',until(g,"!!$('whyT')",20000)); ok(t+'   the reason first, in plain words',"app control on that PC blocked" in g.evaluate("$('whyV')?.textContent||''"),g.evaluate("$('whyV')?.textContent"))
        ok(t+'   and what the PC found below it','Some Endpoint Agent' in g.inner_text('.why')); ok(t+'   it fits',g.evaluate("(d=>d.scrollWidth<=d.clientWidth+1&&d.getBoundingClientRect().right<=innerWidth)($('whyT').closest('dialog'))")); g.screenshot(path='/tmp/nr-why%d.png'%w)
        ok(t+'   the time it happened is in the question',"[datetime]'2026-12-23T22:50:04'" in pc.arg and pc.arg.startswith('<#why#>'),pc.arg[:80]); g.keyboard.press('Escape'); g.wait_for_timeout(300); ok(t+'   closes with Escape, button usable again',not g.evaluate("!!$('whyT')") and until(g,"!document.querySelector('button[aria-label^=\"Find out why\"]').disabled",3000))
        g.evaluate("manageHost(allHosts.find(h=>h.name==='Garage PC'),'actions')"); ok(t+'the result stays in Manage under its own name',until(g,"/Why it didn't update/.test($('mgDlg').innerText)&&!/<#why/.test($('mgDlg').innerText)",8000),g.evaluate("$('mgDlg').innerText.slice(0,300)")); g.keyboard.press('Escape')
        g.evaluate("publishedVer='0.4.2'"); g.evaluate("renderHosts(allHosts)"); ok(t+'a newer version is a new chance','Updating to v0.4.2 on its own soon' in g.evaluate(card) and "didn't start" not in g.evaluate(card),g.evaluate(card))
        ok(t+'no script errors',not errs(g),errs(g)); g.context.close()
    g=page(p); login(g)
    for said,want in (("22:41:50 Windows Defender 1116: Microsoft Defender Antivirus has detected malware or other potentially unwanted software. neiner-remote.exe",'virus protection'),("2026/12/23 22:42:15 launch agent in session 1: Access is denied.",'security software'),("2026/12/23 22:42:15 the run before this one crashed: panic: runtime error",'crashed there'),("2026/12/23 22:42:16.021260 agent pid 1260 started in session 2",'No clear reason'),("22:42:15 CodeIntegrity 3077: Code Integrity determined that a process attempted to load neiner-remote.exe",'app control')):
        ok('verdict: '+want,want in g.evaluate("t=>whyVerdict(t)",said),g.evaluate("t=>whyVerdict(t)",said))
    pc.info.pop('rolledBack'); pc.info.update(version='0.4.2',updateBlocked=dict(v='0.4.3',why="Windows' app control on that PC blocked it")); g.evaluate("publishedVer='0.4.3'")
    ok('a version that was tried and does not run',until(g,"/Version 0.4.3 doesn't run on this PC: Windows' app control on that PC blocked it. It stays on 0.4.2 and tries again later./.test(document.body.innerText)",25000),g.inner_text('#hostlist')[:400]); ok('   without a promise','on its own soon' not in g.evaluate("[...document.querySelectorAll('.host')].find(x=>/Garage PC/.test(x.innerText)).innerText"))
    g.locator('button[aria-label^="Find out why"]').click(); until(g,"!!$('whyT')",20000); ok('   its logs of the last hours are asked for',"$t=Get-Date;$a=$t.AddMinutes(-780)" in pc.arg,pc.arg[:120])
    ok('no script errors',not errs(g),errs(g)); pc.stop=True
done()
