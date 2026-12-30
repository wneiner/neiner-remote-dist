// Goodbyes in a crowd, other PCs' goodbyes, and requests with odd contents.
import {call,login,sql,line,hb,ok,done,sleep,B} from './lib.mjs';
const T=await login();
// races: 40 goodbyes and heartbeats mixed, one PC
const L=await line('race'); hb(L,{version:'0.6.3'}); await sleep(300);
await Promise.all(Array.from({length:60},(_,i)=>i%3?call('/api/host/bye',{tok:'hk',body:{id:'race',why:['sleep','off','defender'][i%3]}}):call('/api/host/poll',{tok:'hk',body:{id:'race',name:'R',info:{version:'0.6.3',n:i}}})));
let h=(await call('/api/hosts',{tok:T})).j.hosts.find(x=>x.id==='race'); ok('mixed goodbyes and check-ins leave a whole status',h&&h.info.version==='0.6.3',h);
hb(L,{version:'0.6.3',x:1}); await sleep(400); h=(await call('/api/hosts',{tok:T})).j.hosts.find(x=>x.id==='race'); ok('and the next check-in clears it',!h.info.bye,h.info); L.close();
// a PC with its own key can't speak for another
const code=(await fetch(B+'/api/installer?name=K',{headers:{authorization:'Bearer '+T}})).headers.get('x-setup-code');
const key=(await call('/api/enroll',{body:{code,id:'own-1'}})).j?.key; ok('own key',/^pc1\./.test(key||''),key);
ok('another PC\'s goodbye is refused',(await call('/api/host/bye',{tok:key,body:{id:'race',why:'defender'}})).s===403); ok('its own is taken',(await call('/api/host/bye',{tok:key,body:{id:'own-1',why:'off'}})).s===200);
const key2=(await call('/api/enroll',{body:{code,id:'own-1'}})).j?.key; ok('setup again: a new key, the old one ends',key2&&key2!==key&&(await call('/api/host/bye',{tok:key2,body:{id:'own-1',why:'off'}})).s===200&&(await call('/api/host/bye',{tok:key,body:{id:'own-1',why:'off'}})).s===401);
for(const b of [null,[],5,'x',{id:{}},{id:'race'},{id:'race',why:['off']},{id:'race',why:{toString:1}},{id:"' OR 1=1 --",why:'off'},{id:'a'.repeat(9999),why:'off'}]){const r=await call('/api/host/bye',{tok:'hk',body:b}); if(r.s>=500) ok('odd goodbye '+JSON.stringify(b).slice(0,40),false,r.s)}
ok('odd goodbyes: no crash',(await call('/api/hosts',{tok:T})).s===200);
for(const [p,b] of [['/api/login',{password:{toString:1}}],['/api/host/poll',{id:{toString:1}}],['/api/host/alert',{id:'race',title:{toString:1}}],['/api/enroll',{code:{toString:1}}]]){const r=await call(p,{tok:'hk',body:b}); ok('no crash: '+p,r.s<500,r.s)}
await sql("DELETE FROM hosts WHERE id IN ('race','own-1')"); done();
