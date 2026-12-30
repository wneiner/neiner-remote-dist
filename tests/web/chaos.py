# Everything that can go wrong at once, again and again: refused, slow and lost requests and a line that comes and goes.
# Whatever happens, the page ends up connected or says what is wrong and offers to try again.
from qa import *
import random
seed.seed(); R=random.Random(int(os.environ.get('SEED','7')))
with sync_playwright() as p:
    g=page(p); login(g); ok('connected once',session(g))
    g.evaluate("""()=>{closeAllDialogs();window.bad=0;window.hits=0;const f=api;api=async(u,b,sig)=>{if(/^\\/api\\/(client|ice)/.test(u)&&Math.random()<bad){hits++;const k=Math.random();await new Promise(r=>setTimeout(r,Math.random()*400));
      if(sig?.aborted)throw new DOMException('x','AbortError');throw k<.4?Object.assign(new Error('Can\\'t reach the server.'),{code:'net'}):Object.assign(new Error('The server had a hiccup.'),{status:[500,413,429,503][Math.floor(k*10)%4]})}return f(u,b,sig)}}""")
    H="JSON.parse(JSON.stringify(S.host))"; stuck=[]; ups=fails=0; g.evaluate(f"window.HH={H}")
    for i in range(24):
        g.evaluate("b=>{bad=b}",R.choice([.2,.5,.8])); g.evaluate("()=>{if(inSession)disconnect();startSession(HH)}")
        for _ in range(R.randint(0,4)):
            g.wait_for_timeout(R.randint(20,700)); g.evaluate(R.choice(["S.pc&&onPcState('disconnected')","S.connected&&onPcState('connected')","S.connected&&autoRetry('test')","retryNow()","window.dispatchEvent(new Event('online'))","onReturnToSession()","(disconnect(),startSession(HH))"]))
        g.wait_for_timeout(300); g.evaluate("bad=0")
        good=until(g,"(S.connected&&$('overlay').hidden)||(!$('overlay').hidden&&!$('ovRetry').hidden)",45000)
        if not good: stuck.append([i,g.evaluate("[S.connected,S.pc?.connectionState,$('ovText').textContent,S.retries]")])
        if g.evaluate("S.connected"): ups+=1
        else: fails+=1; g.click('#ovRetry') if g.is_visible('#ovRetry') else None; good=until(g,"S.connected&&$('overlay').hidden",45000); stuck+=[] if good else [[i,'retry',g.evaluate("$('ovText').textContent")]]
    ok('24 bad starts: never stuck, and once the server is well again it connects',not stuck,stuck); ok('   the faults were real',g.evaluate('hits')>30,g.evaluate('hits')); print('  ',ups,'came back alone,',fails,'after a tap')
    g.wait_for_timeout(2500); ok('nothing left running',g.evaluate("!S.reofferAbort&&!S.blipT&&!S.retryT"),g.evaluate("[!!S.reofferAbort,S.blipT,S.retryT]")); ok('no script errors',not errs(g),errs(g)[:4])
done()
