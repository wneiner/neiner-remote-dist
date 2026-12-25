// alerts on phones: the encryption, who gets one and when, and "tell me when it's back on"
import {call,login,sql,ok,done,line,hb,sleep,B} from './lib.mjs';
import {webcrypto as wc} from 'crypto';
const T=await login(), hub=!process.env.NOHUB, S=wc.subtle, enc=new TextEncoder();
const b64u=b=>Buffer.from(b).toString('base64url'), un=t=>new Uint8Array(Buffer.from(t,'base64url')), cat=(...p)=>new Uint8Array(Buffer.concat(p.map(x=>Buffer.from(x))));
const mac=async(k,d)=>new Uint8Array(await S.sign('HMAC',await S.importKey('raw',k,{name:'HMAC',hash:'SHA-256'},false,['sign']),d));
const pushes=async()=>(await (await fetch(B+'/_push')).json()), mode=m=>fetch(B+'/_pushmode/'+m);
// a pretend phone: makes its keys the way a browser does, and opens what arrives by the book (RFC 8291)
async function phone(name,host='fcm.googleapis.com'){ const k=await S.generateKey({name:'ECDH',namedCurve:'P-256'},true,['deriveBits']),pub=new Uint8Array(await S.exportKey('raw',k.publicKey)),auth=wc.getRandomValues(new Uint8Array(16));
 const ph={endpoint:`https://${host}/fcm/send/${name}`,p256dh:b64u(pub),auth:b64u(auth)};
 ph.on=()=>call('/api/alerts',{tok:T,body:{act:'on',...ph,on:undefined,open:undefined}});
 ph.open=async m=>{const b=new Uint8Array(Buffer.from(m.b,'base64')),salt=b.slice(0,16),rs=new DataView(b.buffer).getUint32(16),n=b[20],as=b.slice(21,21+n);
  const sh=new Uint8Array(await S.deriveBits({name:'ECDH',public:await S.importKey('raw',as,{name:'ECDH',namedCurve:'P-256'},false,[])},k.privateKey,256));
  const ikm=await mac(await mac(auth,sh),cat(enc.encode('WebPush: info\0'),pub,as,[1])),prk=await mac(salt,ikm);
  const cek=(await mac(prk,cat(enc.encode('Content-Encoding: aes128gcm\0'),[1]))).slice(0,16),iv=(await mac(prk,cat(enc.encode('Content-Encoding: nonce\0'),[1]))).slice(0,12);
  const pt=new Uint8Array(await S.decrypt({name:'AES-GCM',iv},await S.importKey('raw',cek,'AES-GCM',false,['decrypt']),b.slice(21+n))); if(pt.at(-1)!==2||rs!==4096) throw new Error('padding'); return JSON.parse(Buffer.from(pt.slice(0,-1)));};
 return ph;}
const pc=(id,info={version:'0.4.0'},name=id)=>call('/api/host/poll',{tok:'hk',body:{id,name,info}});
pc('mom',{version:'0.4.0'},'Mom PC').catch(()=>{}); await sleep(300);
// ---- turning on
const key=(await call('/api/alerts',{tok:T,body:{}})).j.key; ok('the server has a key for alerts',un(key).length===65,key);
ok('and it stays the same',(await Promise.all([1,2,3].map(()=>call('/api/alerts',{tok:T,body:{}})))).every(r=>r.j.key===key));
const a=await phone('a'), b=await phone('b','updates.push.services.mozilla.com');
ok('a phone can turn alerts on',(await a.on()).j.on===true); await a.on(); ok('twice is still one',(await sql('SELECT COUNT(*) n FROM subs'))[0].n===1);
for(const [n,e] of [['a server of someone\'s own','https://evil.example/x'],['http','http://fcm.googleapis.com/x'],['this server\'s insides','https://127.0.0.1/x'],['a look-alike','https://fcm.googleapis.com.evil.example/x'],['a name in front','https://x@evil.example/fcm.googleapis.com'],['nothing','']]) ok('refuses to send alerts to '+n,(await call('/api/alerts',{tok:T,body:{act:'on',endpoint:e,p256dh:a.p256dh,auth:a.auth}})).s===400);
ok('refuses damaged keys',(await call('/api/alerts',{tok:T,body:{act:'on',endpoint:a.endpoint,p256dh:'%%%',auth:a.auth}})).s===400);
for(const t of ['','hk']) ok('only the dashboard can ('+(t||'no sign-in')+')',[401,404].includes((await call('/api/alerts',{tok:t,body:{act:'on',endpoint:a.endpoint,p256dh:a.p256dh,auth:a.auth}})).s));
// ---- asking for help
await pushes(); let r=await call('/api/host/chat',{tok:'hk',body:{id:'mom',text:'I need some help, please.',help:true}}); ok('asking for help says how many were told',r.j.told===1,r.t);
let p=await pushes(); let m=await a.open(p[0]); ok('the phone can read it',m.kind==='help'&&m.title==='Mom PC asks for help'&&m.host==='mom',m); ok('it goes out as urgent',p[0].h.urgency==='high'&&+p[0].h.ttl>0&&p[0].h['content-encoding']==='aes128gcm',p[0].h);
ok('nobody on the way can',!Buffer.from(p[0].b,'base64').toString('latin1').includes('Mom'));
{ const [,t,k]=p[0].h.authorization.match(/^vapid t=([^,]+), k=(.+)$/),[h,c,s]=t.split('.'),cl=JSON.parse(Buffer.from(c,'base64url')); const pub=await S.importKey('raw',un(k),{name:'ECDSA',namedCurve:'P-256'},false,['verify']);
 ok('signed with the server\'s own key',k===key&&await S.verify({name:'ECDSA',hash:'SHA-256'},pub,un(s),enc.encode(h+'.'+c))); ok('for that push service, for under a day',cl.aud==='https://fcm.googleapis.com'&&cl.exp-Date.now()/1000<86400&&cl.exp>Date.now()/1000&&/^https:/.test(cl.sub),cl); }
const mom=async()=>(await call('/api/hosts',{tok:T})).j.hosts.find(h=>h.id==='mom');
ok('the list shows it',(await mom()).help>=0&&(await mom()).help<5000,await mom());
await call('/api/hosts/chat',{tok:T,body:{id:'mom',seen:true}}); ok('"Got it" takes it away everywhere',(await mom()).help===undefined); ok('and the message stays in the chat',(await call('/api/hosts/chat',{tok:T,body:{id:'mom'}})).j.msgs.some(x=>/need some help/.test(x.body)));
await call('/api/host/chat',{tok:'hk',body:{id:'mom',text:'x',help:true}}); pc('mom',{version:'0.4.0'},'Mom PC').catch(()=>{}); await sleep(200); r=await call('/api/client/connect',{tok:T,body:{host:'mom',opts:{}}}); await sleep(200); ok('an invitation alone answers nothing',r.s===200&&(await mom()).help>=0,r.t);
{ const old=(await mom()).helpId; await call('/api/host/chat',{tok:'hk',body:{id:'mom',text:'again',help:true}}); await call('/api/hosts/chat',{tok:T,body:{id:'mom',seen:true,upto:old}}); ok('"Got it" for the first leaves the second',(await mom()).help>=0&&(await mom()).helpId>old);
 await sql("UPDATE hosts SET last_seen = 1000 WHERE id = 'mom'"); r=await call('/api/hosts/chat',{tok:T,body:{id:'mom',text:'hi'}}); ok('an answer that can\'t get there answers nothing',r.s===409&&(await mom()).help>=0,r.t);
 await call('/api/hosts/chat',{tok:T,body:{id:'mom',seen:true}}); ok('being connected does',(await mom()).help===undefined); pc('mom',{version:'0.4.0'},'Mom PC').catch(()=>{}); await sleep(200); }
if(hub){ const w=await line('ack'); hb(w,{version:'0.4.4'},{first:true}); await sleep(400); ok('a check-in is confirmed once it is on record',w.msgs.some(m=>m.ok===true)&&(await sql("SELECT info FROM hosts WHERE id='ack'"))[0]?.info.includes('0.4.4'),w.msgs);
 w.msgs.length=0; await Promise.all([1,2,3,4,5,6].map(async i=>{ hb(w,{version:'0.4.4',i},{first:true}); await call('/api/hosts/cmd',{tok:T,body:{id:'ack',cmd:'stats'}}); })); await sleep(600); const ids=w.msgs.flatMap(m=>m.cmds||[]).map(c=>c.id); ok('while a PC connects no command comes twice, and none gets lost',ids.length===6&&new Set(ids).size===6,ids); w.close(); }
ok('the server says whether it can take a check-in',(await call('/up')).s===200);
await call('/api/host/chat',{tok:'hk',body:{id:'mom',text:'x',help:true}}); await call('/api/hosts/chat',{tok:T,body:{id:'mom',text:'on my way'}}); ok('so does writing back',(await mom()).help===undefined);
await sql("INSERT INTO chat (host,who,body,created) VALUES ('mom','help','old',"+(Date.now()-2*864e5)+")"); ok('a call from two days ago is not shown as new',(await mom()).help===undefined); await sql("DELETE FROM chat WHERE body='old'");
// ---- chat, several devices, a device that is gone
await b.on(); await pushes(); await call('/api/host/chat',{tok:'hk',body:{id:'mom',text:'The printer 🖨️ is "stuck"\n<b>again</b>'}}); await sleep(400); p=await pushes(); ok('a chat message goes to both devices',p.length===2,p.length);
const pa=p.find(x=>x.url===a.endpoint),pb=p.find(x=>x.url===b.endpoint); ok('each can read its own',(await a.open(pa)).body.includes('🖨️')&&(await b.open(pb)).title==='Mom PC'); ok('and not the other\'s',await a.open(pb).then(()=>false,()=>true));
await mode(410); r=await call('/api/host/chat',{tok:'hk',body:{id:'mom',text:'help',help:true}}); ok('nobody reached is said honestly',r.j.told===0,r.t); ok('devices that turned alerts off are forgotten',(await sql('SELECT COUNT(*) n FROM subs'))[0].n===0);
await a.on(); await mode(500); r=await call('/api/host/chat',{tok:'hk',body:{id:'mom',text:'help',help:true}}); ok('a push service with a hiccup keeps the device',r.j.told===0&&(await sql('SELECT COUNT(*) n FROM subs'))[0].n===1);
await mode(0); let t0=Date.now(); r=await call('/api/host/chat',{tok:'hk',body:{id:'mom',text:'help',help:true}}); ok('one that never answers holds nobody up for long',r.s===200&&Date.now()-t0<7000,Date.now()-t0); await mode(201);
// ---- limits
const flood=await Promise.all(Array.from({length:60},(_,i)=>call('/api/host/chat',{tok:'hk',body:{id:'mom',text:'f'+i}}))); await sleep(300); ok('a PC gone wild is stopped',flood.filter(x=>x.s===429).length>0||(await call('/api/host/chat',{tok:'hk',body:{id:'mom',text:'more'}})).s===429); await sql('DELETE FROM chat');
const own=(await call('/api/host/rekey',{tok:'hk',body:{id:'dad'}})).j.key; ok('a PC can\'t ask for help in another\'s name',(await call('/api/host/chat',{tok:own,body:{id:'mom',text:'x',help:true}})).s===403); ok('nor raise its alarms',(await call('/api/host/alert',{tok:own,body:{id:'mom',title:'x'}})).s===403);
// ---- problems found by the daily checkup
await pushes(); r=await call('/api/host/alert',{tok:'hk',body:{id:'mom',key:'disk-C',title:'Drive C: is almost full',text:'2 GB of 118 GB free.'}}); await sleep(400); p=await pushes(); m=await a.open(p[0]); ok('a serious problem reaches the phone',r.s===200&&m.title==='Mom PC: Drive C: is almost full'&&m.kind==='problem'&&/2 GB/.test(m.body),m);
ok('without a title there is no alert',(await call('/api/host/alert',{tok:'hk',body:{id:'mom'}})).s===400);
const al=await Promise.all(Array.from({length:30},()=>call('/api/host/alert',{tok:'hk',body:{id:'mom',key:'k',title:'x'}}))); ok('but not thirty of them',al.filter(x=>x.s===200).length<=13,al.filter(x=>x.s===200).length);
// ---- tell me when it's back on
await sql("INSERT OR REPLACE INTO hosts (id,name,info,last_seen) VALUES ('den','Den PC','{\"version\":\"0.4.0\"}',"+(Date.now()-9e6)+")"); await call('/api/hosts/watch',{tok:T,body:{id:'den',on:true}}); const den=async()=>(await call('/api/hosts',{tok:T})).j.hosts.find(h=>h.id==='den');
ok('the list remembers who asked',(await den()).watch===true&&(await mom()).watch===false); await sleep(300); await pushes();
if(hub){ const w=await line('den'); hb(w,{version:'0.4.0'},{first:true,name:'Den PC'}); } else await pc('den',{version:'0.4.0'},'Den PC'); await sleep(700); p=await pushes(); m=p.length&&await a.open(p[0]); ok('one alert when it is back',p.length===1&&m.title==='Den PC is back on'&&m.kind==='on',m||p.length); ok('and then no more',(await den()).watch===false);
await call('/api/hosts/watch',{tok:T,body:{id:'den',on:true}}); await call('/api/hosts/watch',{tok:T,body:{id:'den',on:false}}); ok('can be taken back',(await den()).watch===false);
await call('/api/hosts/watch',{tok:T,body:{id:'den',on:true}}); await call('/api/hosts/forget',{tok:T,body:{id:'den'}}); ok('a removed PC is not waited for',(await sql('SELECT COUNT(*) n FROM watch'))[0].n===0); await call('/api/hosts/watch',{tok:T,body:{id:'nobody',on:true}}); ok('nor one that never was',(await sql('SELECT COUNT(*) n FROM watch'))[0].n===0);
await sql("INSERT OR REPLACE INTO hosts (id,name,info,last_seen) VALUES ('poll','Old line','{}',"+(Date.now()-9e6)+")"); await call('/api/hosts/watch',{tok:T,body:{id:'poll',on:true}}); await pushes(); await pc('poll',{version:'0.4.0'},'Old line'); await sleep(300); p=await pushes(); ok('works for a PC without an open line too',p.length===1,p.length+' '+(p[0]&&JSON.stringify(await a.open(p[0]))));
// ---- test alert, off
await pushes(); r=await call('/api/alerts',{tok:T,body:{act:'test'}}); ok('the test alert arrives',r.j.told===1&&(await a.open((await pushes())[0])).test===true); await call('/api/alerts',{tok:T,body:{act:'off',endpoint:a.endpoint}}); ok('off is off',(await sql('SELECT COUNT(*) n FROM subs'))[0].n===0&&(await call('/api/alerts',{tok:T,body:{act:'test'}})).j.told===0);
for(let i=0;i<14;i++) await (await phone('m'+i)).on(); ok('at most ten devices, the newest',(await sql('SELECT COUNT(*) n FROM subs'))[0].n===10&&(await sql("SELECT COUNT(*) n FROM subs WHERE endpoint LIKE '%/m13'"))[0].n===1);
// ---- the page as an app
const man=await (await fetch(B+'/app.webmanifest')).json(); ok('the app has a name, a start and icons',man.name==='neiner//remote'&&man.start_url==='/'&&man.icons.length===4); for(const i of new Set(man.icons.map(x=>x.src))){const x=await fetch(B+i),d=Buffer.from(await x.arrayBuffer());ok(i+' is that size',x.headers.get('content-type')==='image/png'&&i.includes('-'+d.readUInt32BE(16)+'.'),d.length)}
const sw=await fetch(B+'/sw.js'); ok('the alert worker is served as a script, never stale',/javascript/.test(sw.headers.get('content-type'))&&sw.headers.get('cache-control')==='no-cache'); ok('and never answers for the network',!/["']fetch["']/.test(await sw.text()));
// ---- the helper's name
{ const me=async n=>call('/api/me',{tok:T,body:{name:n}}); ok('the name comes from the settings until one is set',(await call('/api/hosts',{tok:T})).j.me==='Wade'); const w=hub&&await line('mom'); if(w){hb(w,{version:'0.4.0'},{first:true,name:'Mom PC'});await sleep(300)}
 ok('a new name is kept',(await me('  Wade <b>N</b>\u0000 ')).j.me==='Wade <b>N</b>'&&(await call('/api/hosts',{tok:T})).j.me==='Wade <b>N</b>'); ok('an empty one is refused, a long one cut',(await me('  ')).s===400&&(await me('x'.repeat(99))).j.me.length===40); await me('Wade & Co'); await sleep(200);
 if(w){ ok('PCs with an open line hear it at once',w.msgs.some(m=>m.helper==='Wade & Co'),w.msgs); const w2=await line('dad2'); hb(w2,{version:'0.4.0'},{first:true,name:'x'}); await sleep(300); ok('others when they come back',w2.msgs.some(m=>m.helper==='Wade & Co')); w2.close(); }
 ok('a PC can\'t set it',[401,404].includes((await call('/api/me',{tok:'hk',body:{name:'x'}})).s)); const c=(await call('/api/installer/link',{tok:T,body:{name:'q'}})).j.code; ok('a new PC gets it',(await call('/api/enroll',{body:{code:c,id:'np'}})).j.helper==='Wade & Co'); const c2=(await call('/api/installer/link',{tok:T,body:{name:'q'}})).j.code; const t=await (await fetch(B+'/get/'+c2,{headers:{'user-agent':'Windows NT 10'}})).text(); ok('and the page that sets it up, safely',t.includes('Let Wade &#38; Co help')); await me('Wade'); }
// ---- setting up a PC by link
{ const WIN={'user-agent':'Mozilla/5.0 (Windows NT 10.0; Win64; x64) Edg/131'}, get=(u,h=WIN,o={})=>fetch(u.replace(/^https?:\/\/[^/]+/,B),{headers:h,...o}), wipe=()=>sql("DELETE FROM authfail");
 ok('only the dashboard makes links',(await call('/api/installer/link',{body:{name:'x'}})).s===401); const l=(await call('/api/installer/link',{tok:T,body:{name:'Mom <b>PC</b>'}})).j; ok('a link with a setup code in it',/\/get\/([A-Z2-7]{4}-){2}[A-Z2-7]{4}$/.test(l.url)&&l.url.endsWith(l.code),l);
 let x=await get(l.url), t=await x.text(); ok('on Windows: one button and three steps',x.status===200&&/Let Wade help with this computer/.test(t)&&(t.match(/<li>/g)||[]).length===3&&t.includes(`href="/get/${l.code}/setup"`)); ok('nothing on it can run, or be framed',!/<script/i.test(t)&&/default-src 'none'/.test(x.headers.get('content-security-policy'))&&x.headers.get('x-frame-options')==='DENY'&&/noindex/.test(t));
 t=await (await get(l.url,{'user-agent':'Mozilla/5.0 (Linux; Android 15) Mobile'})).text(); ok('on a phone: says where to open it',/Open this on the computer/.test(t)&&t.includes('/get/'+l.code)&&!/class="go"/.test(t));
 for(let i=0;i<3;i++) await get(l.url,WIN,{method:'HEAD'}); x=await get(l.url+'/setup'); const d=await x.arrayBuffer(); ok('the button gives the installer, with the code in its name',x.status===200&&d.byteLength===300000&&x.headers.get('content-disposition').includes(`neiner-remote-setup-${l.code}.exe`),[x.status,d.byteLength]);
 ok('looking and downloading use nothing up',(await get(l.url)).status===200); ok('small letters and no dashes work too',(await get(B+'/get/'+l.code.toLowerCase().replace(/-/g,''))).status===200);
 ok('0, 1 and 8 are read as the letters they look like',(await get(B+'/get/'+l.code.replace(/O/g,'0').replace(/I/g,'1').replace(/B/g,'8'))).status===200); const en=await call('/api/enroll',{body:{code:l.code,id:'linkpc'}}); ok('setup with it works, under the name given',en.s===200&&en.j.name==='Mom <b>PC</b>',en.t); x=await get(l.url); t=await x.text(); ok('then the link says it was used',x.status===410&&/already used/.test(t)); ok('and gives no more installers',(await get(l.url+'/setup')).status===410);
 const l2=(await call('/api/installer/link',{tok:T,body:{name:''}})).j; await sql('UPDATE enroll SET exp=1'); x=await get(l2.url); ok('an old link says so',x.status===404&&/doesn't work any more/.test(await x.text())); await wipe();
 for(const u of ['/get/','/get/%00%ff','/get/<script>alert(1)</script>','/get/'+'A'.repeat(5000),'/get/AAAA-AAAA-AAAA/../../api/hosts','/get/x/y/z']) { const r=await get(B+u).catch(e=>({status:0,text:async()=>String(e)})), b=await r.text(); if(![404,401].includes(r.status)||/<script/i.test(b)) ok('odd link '+u.slice(0,40),false,r.status); } ok('odd links do no harm',true); await wipe();
 const g=await Promise.all(Array.from({length:14},()=>get(B+'/get/AAAA-BBBB-CCCC'))); ok('guessing links is stopped',(await get(B+'/get/AAAA-BBBB-CCCD')).status===429&&(await call('/api/enroll',{body:{code:'AAAABBBBCCCD',id:'q'}})).s===429,g.map(r=>r.status)); await wipe(); }
// ---- commands behind the new buttons
for(const [c,s] of [['programs',200],['history',200],['checkup',200],['fix',200],['end',200],['helpicon',200],['format-c',400]]) { const x=await call('/api/hosts/cmd',{tok:T,body:{id:'mom',cmd:c}}); if(x.s!==s) ok('command '+c,false,x.t); } ok('new commands are accepted, made-up ones not',true);
const ids=(await sql("SELECT id,cmd FROM cmds WHERE host='mom' AND cmd IN ('programs','checkup')")); for(const x of ids) await call('/api/host/cmdresult',{tok:'hk',body:{id:'mom',cmdId:x.id,ok:true,out:'{"items":[],"n":"'+x.cmd+'"}'}});
const lst=(await call('/api/hosts/cmds',{tok:T,body:{id:'mom'}})).j; ok('the last checkup is kept, and none of this clutters the results',/checkup/.test(lst.checkup)&&!lst.cmds.some(c=>['programs','history','checkup'].includes(c.cmd)),lst);
const pid=ids.find(x=>x.cmd==='programs').id; await call('/api/hosts/cmdget',{tok:T,body:{cmdId:pid}}); ok('a program list is thrown away once it was read',(await sql('SELECT COUNT(*) n FROM cmds WHERE id='+pid))[0].n===0);
done();
