// Attacks on the server: junk, floods, guessing, huge bodies, stale state.
import {call,login,sql,ok,done,line,hb,sleep,B,D} from './lib.mjs';
const T=await login();
// ---- W1: an idle PC on the line, last heard-from info 50 s ago, but line alive (pings)
const w=await line('idle1'); hb(w); await sleep(300); w.send('ping'); await sleep(200);
await sql("UPDATE hosts SET last_seen = last_seen - 52000 WHERE id='idle1'");
let h=(await call('/api/hosts',{tok:T})).j.hosts.find(x=>x.id==='idle1'); ok('idle PC shows online',h.online);
let c=await call('/api/client/connect',{tok:T,body:{host:'idle1',opts:{}}}); ok('W1 connect to an idle online PC',c.s===200,c.t);
await sleep(300); ok('W1 PC got the connect',w.msgs.some(m=>m.msgs?.[0]?.t==='connect'),w.msgs);
c=await call('/api/hosts/chat',{tok:T,body:{id:'idle1',text:'hi'}}); ok('W1 chat to an idle online PC',c.s===200,c.t);
await sql("INSERT INTO hosts(id,name,info,last_seen,ip) VALUES('asleep','A','{\"mac\":\"aa:bb:cc:dd:ee:ff\"}',1,'7.7.7.7')");
await sql("UPDATE hosts SET ip='7.7.7.7', info='{\"version\":\"0.3.15\",\"mac\":\"aa:bb:cc:dd:ee:01\"}', last_seen=last_seen-52000 WHERE id='idle1'");
h=(await call('/api/hosts',{tok:T})).j.hosts.find(x=>x.id==='asleep'); ok('wake offered',h.wake);
c=await call('/api/hosts/wake',{tok:T,body:{id:'asleep'}}); ok('W1 wake through an idle online PC',c.s===200,c.t);
// ---- W2
const w2=await line('big'); hb(w2,{version:'0.3.15',capErr:'x'.repeat(9000)}); await sleep(400);
c=await call('/api/hosts',{tok:T}); ok('W2 dashboard survives one PC with a huge status',c.s===200&&c.j?.hosts?.length>1,c.s+' '+c.t.slice(0,120));
c=await call('/api/sharedkey',{tok:T,body:{}}); ok('W2 shared key list survives',c.s===200,c.s+c.t.slice(0,100));
await sql("DELETE FROM hosts WHERE id='big'"); w2.close();
await sql("INSERT INTO hosts(id,name,info,last_seen) VALUES('bad','B','{\"version\":\"0.3',1)");
c=await call('/api/hosts',{tok:T}); ok('W2 dashboard survives broken stored status',c.s===200&&!!c.j,c.s+' '+c.t.slice(0,120));
c=await call('/api/sharedkey',{tok:T,body:{}}); ok('W2 shared key survives broken status',c.s===200,c.s);
await sql("DELETE FROM hosts WHERE id='bad'");
// ---- a PC that says goodbye
{ const L=await line('byer'); hb(L,{version:'0.6.3'}); await sleep(400); L.close(); await sleep(300);
  const bye=(why,id='byer')=>call('/api/host/bye',{tok:'hk',body:{id,why}}), look=async()=>(await call('/api/hosts',{tok:T})).j.hosts.find(x=>x.id==='byer');
  ok('bye: a PC says that it goes to sleep',(await bye('sleep')).s===200&&(await look()).info.bye==='sleep',(await look()).info); ok('bye: only reasons there are',(await bye('<b>')).s===400&&(await bye('__proto__')).s===400&&(await look()).info.bye==='sleep');
  ok('bye: Defender took it away',(await bye('defender')).s===200&&(await look()).info.bye==='defender'); await sql("UPDATE hosts SET info='{oops' WHERE id='byer'"); ok('bye: a broken status is no obstacle',(await bye('off')).s===200&&(await look()).info.bye==='off');
  ok('bye: not without a key',(await call('/api/host/bye',{body:{id:'byer',why:'off'}})).s===401); ok('bye: a PC nobody knows',(await bye('off','nobody')).s===200);
  const M=await line('byer'); hb(M,{version:'0.6.3'}); await sleep(500); ok('bye: back, and the reason is forgotten',(await look()).info.bye===undefined&&(await look()).online,(await look())); M.close(); await sql("DELETE FROM hosts WHERE id='byer'"); }
// ---- W3 parallel guesses
await sql("DELETE FROM authfail");
let rs=await Promise.all(Array.from({length:60},(_,i)=>call('/api/login',{body:{password:'no'+i}})));
const tried=rs.filter(r=>r.s===401).length; ok('W3 60 parallel wrong passwords: at most 6 really tried',tried<=6,'tried '+tried+', 429s '+rs.filter(r=>r.s===429).length);
await sql("DELETE FROM authfail");
// ---- W5 forget
const k=(await call('/api/host/rekey',{tok:'hk',body:{id:'own1'}})).j.key; const w5=await line('own1',k); hb(w5); await sleep(300);
await call('/api/host/poll',{tok:k,body:{id:'own1',name:'x',info:{}}}); // fills the cache
await sql("DELETE FROM pckeys WHERE id='own1'"); await sql("DELETE FROM hosts WHERE id='own1'"); // as if another server copy handled the removal
let again; try{again=await line('own1',k); hb(again); await sleep(400)}catch(e){again=null}
const back=(await sql("SELECT 1 x FROM hosts WHERE id='own1'")).length; ok('W5 a removed PC can\'t come back with its old key',!again||!back,'row back: '+back);
const pr=call('/api/host/poll',{tok:k,body:{id:'own1',name:'x',info:{}}}); await sleep(500); ok('W5 nor by checking in',!(await sql("SELECT 1 x FROM hosts WHERE id='own1'")).length); await pr;
// ---- W6/7
await sql("INSERT INTO cmds(host,cmd,status,created) VALUES('idle1','run','sent',"+(Date.now()-700000)+")");
c=await call('/api/hosts/cmds',{tok:T,body:{id:'idle1'}}); ok('W6 a command that never answered says so',c.j.cmds.find(x=>x.cmd==='run')?.status!=='sent',c.j.cmds);
await sql("INSERT INTO hosts(id,name,info,last_seen) VALUES('off','O','{}',1)"); await sql("DELETE FROM cmds");
await call('/api/hosts/cmd',{tok:T,body:{id:'off',cmd:'reboot'}}); await sql("UPDATE cmds SET created=created-120000 WHERE host='off'");
const w7=await line('off'); hb(w7,{version:'0.3.15'},{first:true}); await sleep(500); ok('W7 a two-minute-old restart isn\'t carried out',!w7.msgs.some(m=>m.cmds?.some(x=>x.cmd==='reboot')),w7.msgs);
// ---- W10
c=await call('/api/hosts/cmd',{tok:T,body:{id:'nope',cmd:'stats'}}); ok('W10 command for an unknown PC is refused',c.s===404,c.s+c.t);
c=await call('/api/hosts/rename',{tok:T,body:{id:'nope',name:'x'}}); ok('W10 rename unknown PC is refused',c.s===404,c.s+c.t);
// ---- W15
w.send('null'); w.send('[]'); w.send('"x"'); w.send('5'); w.send('{"t":"hb","name":{"a":1},"info":"str"}'); w.send('{"t":"hb","info":null}'); await sleep(400); w.send('ping'); hb(w); await sleep(300); ok('W15 line survives junk',!w.dead,w.dead);
c=await call('/api/hosts',{tok:T}); ok('W15 dashboard fine after junk',c.s===200&&typeof c.j.hosts.find(x=>x.id==='idle1').info==='object',c.t.slice(0,200));
// ---- W4 fuzz every route with junk
const routes=['/api/login','/api/enroll','/api/ice','/api/hosts','/api/hosts/cmd','/api/hosts/wake','/api/hosts/cmdget','/api/hosts/chat','/api/sharedkey','/api/2fa','/api/hosts/cmds','/api/hosts/rename','/api/release','/api/client/connect','/api/client/send','/api/client/poll','/api/hosts/forget','/api/host/rekey','/api/host/poll','/api/host/cmdresult','/api/host/chat','/api/host/send','/api/agent/manifest','/api/agent/bin','/api/host/ws','/api/nope','/api/','/api//hosts'];
const J=[null,0,-1,1.5,1e300,'','x','x'.repeat(5000),"'; DROP TABLE hosts;--",'\u0000','😀\ud800',true,[],[1],{},{a:1}]; const F=['id','cmd','arg','host','sid','sidTok','data','name','info','text','after','cmdId','ok','out','password','code','device','act','version','sha256','sig','bin_url','opts'];
let bad=[],n=0; const one=async(p,o,d)=>{n++;const r=await call(p,o);if(r.s>=500&&!r.j||r.s>=500&&!/^\/api\/agent/.test(p))bad.push(p+' '+d+' -> '+r.s+' '+r.t.slice(0,90))};
for(const p of routes) for(const [who,tok] of [['client',T],['pc','hk'],['nobody','zz']]) { const js=[];
  if(!/poll/.test(p)) for(const v of J){ const b={}; for(const f of F) b[f]=v; js.push(one(p,{tok,body:b},who+' all='+JSON.stringify(v)?.slice(0,20))) }
  for(const raw of ['','{','null','[]','"x"','5','\u0000']) if(!/poll/.test(p)||who==='nobody') js.push(one(p,{tok,raw},who+' raw='+raw)); js.push(one(p,{tok,method:'GET'},who+' GET')); js.push(one(p,{tok,method:'PUT',raw:'{}'},who+' PUT')); js.push(one(p,{tok,method:'DELETE'},who+' DELETE')); await Promise.all(js); await sql("DELETE FROM authfail"); }
ok('W4 '+n+' junk requests: no crash pages',!bad.length,[...new Set(bad)].slice(0,12).join('\n        ')+' ('+bad.length+')');
c=await call('/api/hosts',{tok:T}); ok('dashboard still fine after the junk',c.s===200&&!!c.j,c.t.slice(0,200));
// ---- W8 huge body without signing in
{ const t0=Date.now(); let r; try{ r=await fetch(D+'/api/login',{method:'POST',body:new Uint8Array(60e6),headers:{'content-type':'application/json'}}); }catch(e){ r={status:'cut '+e.cause?.code} } ok('W8 60 MB body refused',r.status===413||String(r.status).startsWith('cut'),r.status); }
{ let sent=0; const rs=new ReadableStream({pull(c){ if(sent>2e6){c.close();return} sent+=65536; c.enqueue(new Uint8Array(65536)) }}); let r; try{ r=await fetch(D+'/api/login',{method:'POST',body:rs,duplex:'half'}) }catch(e){ r={status:'cut'} } ok('W8 endless body without a length refused',r.status===413||r.status==='cut',r.status); }
c=await call('/api/hosts/cmd',{tok:T,body:{id:'idle1',cmd:'run',arg:'x'.repeat(5000)}}); ok('long command goes through whole',(await sql("SELECT length(arg) n FROM cmds ORDER BY id DESC LIMIT 1"))[0].n===5000);
c=await call('/api/hosts/cmd',{tok:T,body:{id:'idle1',cmd:'run',arg:'x'.repeat(20001)}}); ok('too long a command is refused, not cut',c.s===400,c.s);
// ---- release label follows what is published
await sql("INSERT OR REPLACE INTO release(id,version,manifest_url,updated) VALUES(1,'0.0.1','http://127.0.0.1:8790/_man',1)");
c=await call('/api/release',{tok:T}); ok('W11 latest version comes from the published release',c.j.release.version==='9.8.7',c.t); await sleep(300);
ok('W11 and is remembered',(await sql("SELECT version v FROM release"))[0].v==='9.8.7');
// ---- 2FA under parallel guessing
await sql("DELETE FROM authfail");
{ const s=(await call('/api/2fa',{tok:T,body:{act:'start'}})).j.secret; const {createHmac}=await import('crypto');
  const b32=t=>{const A='ABCDEFGHIJKLMNOPQRSTUVWXYZ234567';let v=0,b=0,o=[];for(const c of t){v=(v<<5)|A.indexOf(c);b+=5;if(b>=8){b-=8;o.push((v>>b)&255);v&=(1<<b)-1}}return Buffer.from(o)};
  const code=(d=0)=>{const m=Buffer.alloc(8);m.writeUInt32BE(Math.floor(Date.now()/30000)+d,4);const h=createHmac('sha1',b32(s)).update(m).digest(),o=h[19]&15;return String((h.readUInt32BE(o)&0x7fffffff)%1e6).padStart(6,'0')};
  const on=await call('/api/2fa',{tok:T,body:{act:'confirm',code:code(-1)}}); ok('codes on',on.j.on,on.t);
  const g=await Promise.all(Array.from({length:80},(_,i)=>fetch(D+'/api/login',{method:'POST',headers:{'cf-connecting-ip':'1.1.1.'+i},body:JSON.stringify({password:'pw',code:String(100000+i)})}).then(r=>r.status)));
  ok('W3 80 parallel wrong codes: at most 11 really tried',g.filter(x=>x===401).length<=11,g.filter(x=>x===401).length+' tried');
  const lk=await call('/api/login',{body:{password:'pw',code:code()}}); ok('then even the right code waits',lk.s===429,lk.s+lk.t);
  await sql("DELETE FROM authfail"); const r2=await call('/api/login',{body:{password:'pw',code:code()}}); ok('and works after the wait',r2.s===200&&r2.j.token,r2.t);
  ok('count cleared after signing in',!(await sql("SELECT * FROM authfail")).length); await sql("DELETE FROM settings WHERE k='totp'"); }
{ const seen=new Set(); let good=true; for(let i=0;i<3;i++){ const g=await fetch(B+'/'), n=g.headers.get('content-security-policy').match(/script-src 'nonce-([0-9a-f-]{36})';/)?.[1], h=await g.text(); good&&=!!n&&h.split('<script').length===2&&h.includes('<script nonce="'+n+'">'); seen.add(n); } ok('only the page\'s own script may run, with a new token every load',good&&seen.size===3); }
done();
