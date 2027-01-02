// second look at the server: races, replays, odd orders, and PCs without a line
import {call,login,sql,ok,done,line,hb,sleep,B,D} from './lib.mjs';
const T=await login(), hub=!process.env.NOHUB;
// one-time picture handed out once even when asked twice at once
await call('/api/host/poll',{tok:'hk',body:{id:'z',name:'Z',info:{version:'0.3.16'}}}).catch(()=>{});
const id=(await call('/api/hosts/cmd',{tok:T,body:{id:'z',cmd:'peek'}})).j.cmdId; await call('/api/host/cmdresult',{tok:'hk',body:{id:'z',cmdId:id,ok:true,out:'PIC'}});
const two=await Promise.all([1,2].map(()=>call('/api/hosts/cmdget',{tok:T,body:{cmdId:id}}))); ok('a picture asked for twice at once: no crash, someone gets it',two.some(r=>r.j.result==='PIC')&&two.every(r=>r.s<500),two.map(r=>r.s)); ok('and it is gone after',(await call('/api/hosts/cmdget',{tok:T,body:{cmdId:id}})).s===404);
// result for another PC's command
const c2=(await call('/api/hosts/cmd',{tok:T,body:{id:'z',cmd:'stats'}})).j.cmdId; const k=(await call('/api/host/rekey',{tok:'hk',body:{id:'other'}})).j.key;
await call('/api/host/cmdresult',{tok:k,body:{id:'other',cmdId:c2,ok:true,out:'fake'}}); ok('a PC can\'t answer another PC\'s command',(await call('/api/hosts/cmdget',{tok:T,body:{cmdId:c2}})).j.result!=='fake'); ok('nor by naming it',(await call('/api/host/cmdresult',{tok:k,body:{id:'z',cmdId:c2,ok:true,out:'fake'}})).s===403);
// PC keys are not client tokens and the other way round
for(const p of ['/api/hosts','/api/hosts/cmd','/api/2fa','/api/installer','/api/client/connect','/api/hosts/forget','/api/release','/api/sharedkey']) for(const [n,t] of [['pc key',k],['shared key','hk'],['nothing',''],['token with a bad signature',T.slice(0,-2)+'xx'],['old token','1.'+T.split('.')[1]],['token plus junk',T+'.x']]) { const r=await call(p,{tok:t,body:{id:'z',cmd:'stats',act:'off'}}); if(![401,403,404].includes(r.s)) ok(p+' refuses '+n,false,r.s+r.t.slice(0,80)); } ok('dashboard routes refuse every wrong kind of key',true);
for(const p of ['/api/host/poll','/api/host/cmdresult','/api/host/chat','/api/host/send','/api/host/rekey']) { const r=await call(p,{tok:T,body:{id:'z',text:'x'}}); if(r.s!==404&&r.s!==401) ok(p+' refuses a dashboard token',false,r.s); } ok('PC routes refuse the dashboard token',true);
// session tokens
const a=await call('/api/client/connect',{tok:T,body:{host:'z',opts:{}}}); if(a.s===200){ for(const [n,b] of [['no token',{sid:a.j.sid}],['another session\'s',{sid:a.j.sid,sidTok:'x'.repeat(43)}],['none at all',{}]]) for(const p of ['/api/client/poll','/api/client/send']) ok(p+' with '+n+' refused',(await call(p,{tok:T,body:b})).s===403); }
ok('two connects get different sessions',new Set((await Promise.all([1,2,3].map(()=>call('/api/client/connect',{tok:T,body:{host:'z',opts:{}}})))).map(r=>r.j.sid)).size===3);
// what the PC answers reaches the page at once, not at the next look a second later
{ const x=(await call('/api/client/connect',{tok:T,body:{host:'z',opts:{}}})).j, waits=[]; for(const d of [150,400,700,1100]) { let sent=0; const w=call('/api/client/poll',{tok:T,body:{sid:x.sid,sidTok:x.sidTok}}).then(r=>({t:performance.now()-sent,r})); await sleep(d); sent=performance.now(); await call('/api/host/send',{tok:'hk',body:{id:'z',sid:x.sid,data:{type:'offer',n:d}}}); const {t,r}=await w; if(r.j.msgs?.[0]?.data?.n!==d) waits.push('lost '+d); else waits.push(Math.round(t)); }
  ok('an answer from the PC is handed on within half a second',waits.every(t=>t<500),waits.join()); }
// a request nobody waits for any more must not take what the next one is waiting for
{ const x=(await call('/api/client/connect',{tok:T,body:{host:'z',opts:{}}})).j, hear=(after)=>call('/api/client/poll',{tok:T,body:{sid:x.sid,sidTok:x.sidTok,after}}).then(r=>r.j), say=(n)=>call('/api/host/send',{tok:'hk',body:{id:'z',sid:x.sid,data:{type:'offer',n}}}), ns=(r)=>r.msgs.map(m=>m.data.n).join();
  const old=hear(0); await sleep(200); const neu=hear(0); await sleep(200); await say(1); const [o,w]=await Promise.all([old,neu]); ok('two requests at once: both hear it',ns(o)==='1'&&ns(w)==='1',[ns(o),ns(w)]);
  const next=hear(w.at); await sleep(300); await say(2); await say(3); let r=await next, got=ns(r); while(!got.endsWith('3')) { r=await hear(r.at); got+=','+ns(r); } ok('what has arrived does not come again, and nothing is left out',got==='2,3',got);
  ok('the last one is still there for whoever missed it',ns(await hear(w.at))==='2,3'); const late=ns(await hear(r.at)); ok('and quiet after that',late==='',late);
  await say(4); ok('a page from before still gets its mail',(await call('/api/client/poll',{tok:T,body:{sid:x.sid,sidTok:x.sidTok,after:'x'}})).j.msgs.at(-1).data.n===4);
  await sql(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<250) INSERT INTO msgs (box, body, created) SELECT 'client:${x.sid}', '{"data":{"type":"cand"}}', ${Date.now()-600000} FROM n`);
  await say(5); let all=[], q=await hear(r.at); while(q.msgs.length) { all.push(...q.msgs); if (all.some(m=>m.data.n===5)) break; q=await hear(q.at); } ok('a long session with hundreds of old ones still hears the new one',all.some(m=>m.data.n===5),all.length); }
// setup code used on two PCs at once: exactly one wins
const inst=await fetch(B+'/api/installer?name='+encodeURIComponent('A"<b>\r\n'+'x'.repeat(90)),{headers:{authorization:'Bearer '+T}}); const code=inst.headers.get('x-setup-code'); await inst.arrayBuffer(); ok('odd PC name gives a clean file name',/^neiner-remote-setup-[A-Z2-7-]{14}\.exe$/.test(inst.headers.get('content-disposition').match(/filename="([^"]+)"/)[1]));
const race=await Promise.all(['pcA','pcB','pcC'].map(id=>call('/api/enroll',{body:{code,id}}))); ok('one setup code on three PCs at once: one wins',race.filter(r=>r.s===200).length===1,race.map(r=>r.s));
await sql("UPDATE enroll SET exp=1"); ok('an old setup code is worthless',(await call('/api/enroll',{body:{code,id:'pcA'}})).s===403);
// hostile names from a PC
await call('/api/host/poll',{tok:'hk',body:{id:'evil',name:'<img src=x onerror=alert(1)>',info:{user:'<script>1</script>',version:'<b>'}}}); const ev=(await call('/api/hosts',{tok:T})).j.hosts.find(h=>h.id==='evil'); ok('names are passed on as plain data',ev?.name.startsWith('<img')); 
// chat limits
const L=await line('z').catch(()=>null); if(L){hb(L,{version:'0.3.16'});await sleep(200)}
const ch=await call('/api/hosts/chat',{tok:T,body:{id:'z',text:'x'.repeat(5000)}}); ok('chat text is limited',ch.s===200&&ch.j.msgs.at(-1).body.length===1000,ch.t.slice(0,80)); await Promise.all(Array.from({length:30},(_,i)=>call('/api/hosts/chat',{tok:T,body:{id:'z',text:'m'+i}}))); const m=(await call('/api/hosts/chat',{tok:T,body:{id:'z',after:0}})).j.msgs; ok('30 chat messages at once are all kept',m.filter(x=>/^m\d/.test(x.body)).length===30,m.length);
if(hub){ await sleep(300); const got=L.msgs.flatMap(x=>x.cmds||[]).filter(c=>/^m\d/.test(c.arg||'')); ok('and all reach the PC, none twice',got.length===30&&new Set(got.map(c=>c.arg)).size===30,got.length);
 // a line that is replaced twenty times in a row
 const ls=[]; for(let i=0;i<20;i++) ls.push(line('z')); const w=await Promise.all(ls); await sleep(500); await call('/api/hosts/cmd',{tok:T,body:{id:'z',cmd:'services'}}); await sleep(300); const got1=w.filter(x=>x.msgs.some(m=>m.cmds?.some(c=>c.cmd==='services'))).length; ok('20 lines at once for one PC: only one is in use',got1===1,got1); w.filter(x=>x.dead===undefined).forEach(x=>hb(x)); await sleep(200); ok('and it counts as online',(await call('/api/hosts',{tok:T})).j.hosts.find(h=>h.id==='z').online);
 const big=w.find(x=>x.dead===undefined); big.send('x'.repeat(900000)); await sleep(300); ok('a 900 KB message doesn\'t bring the line down',big.dead===undefined||big.dead!==1011,big.dead); }
if(hub){ // work that piled up while a PC was away, and a database that stumbles
 await sql("DELETE FROM cmds"); await sql("INSERT OR REPLACE INTO hosts(id,name,info,last_seen) VALUES('away','A','{}',1)"); for(let i=0;i<13;i++) await call('/api/hosts/cmd',{tok:T,body:{id:'away',cmd:'stats',arg:'n'+i}});
 const w=await line('away'); hb(w,{version:'0.3.16'},{first:true}); await sleep(700); const got=w.msgs.flatMap(m=>m.cmds||[]).map(c=>c.arg); ok('13 waiting commands are all handed over, in order',got.join()===Array.from({length:13},(_,i)=>'n'+i).join(),got);
 await sql("ALTER TABLE hosts RENAME TO hosts_x"); hb(w,{version:'0.3.16',user:'x'}); await sleep(400); const c=await call('/api/hosts',{tok:T}); ok('database trouble: a readable error, no crash page',c.s===500&&!!c.j?.error&&!/SQL|D1/.test(c.t),c.t.slice(0,120)); await sql("ALTER TABLE hosts_x RENAME TO hosts"); hb(w,{version:'0.3.16',user:'y'}); await sleep(400);
 const h=(await call('/api/hosts',{tok:T})).j.hosts.find(h=>h.id==='away'); ok('and the line is still there afterwards',w.dead===undefined&&h.info.user==='y'&&h.online,w.dead); }
// the list with many PCs
await sql("WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<300) INSERT INTO hosts(id,name,info,last_seen) SELECT 'm'||i,'PC '||i,'{\"version\":\"0.3.15\",\"user\":\"u\"}',1 FROM n"); const t0=Date.now(); const many=await call('/api/hosts',{tok:T}); ok('300 PCs listed in '+(Date.now()-t0)+' ms',many.j.hosts.length>300); await sql("DELETE FROM hosts WHERE id LIKE 'm%'");
done();
