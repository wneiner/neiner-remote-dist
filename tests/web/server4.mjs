// a PC whose connection comes and goes: counted, explained, forgotten once it's calm
import {call,login,sql,ok,done,line,hb,sleep} from './lib.mjs';
const T=await login(), hub=!process.env.NOHUB;
const poll=async(id,ip)=>{call('/api/host/poll',{tok:'hk',ip,body:{id,name:id,info:{version:'0.3.9'}}}).catch(()=>{});await sleep(150)};
const back=(id,ms)=>sql(`UPDATE hosts SET last_seen = last_seen - ${ms}, gap_at = gap_at - ${ms}, gap_from = gap_from - ${ms} WHERE id='${id}'`); // time goes by
const row=async id=>(await sql(`SELECT gap_n n, gap_at a, gap_from f FROM hosts WHERE id='${id}'`))[0], seen=async id=>(await call('/api/hosts',{tok:T})).j.hosts.find(h=>h.id===id);
await poll('w1'); ok('a PC that is new has no gaps',!(await row('w1')).n&&!(await seen('w1')).drops);
await back('w1',25000); await poll('w1'); ok('a check-in that is a little late is no gap',!(await row('w1')).n,await row('w1'));
await back('w1',90000); await poll('w1'); await back('w1',100000); await poll('w1'); ok('two gaps are counted, but nothing is said yet',(await row('w1')).n===2&&!(await seen('w1')).drops,await row('w1'));
await back('w1',200000); await poll('w1'); let s=await seen('w1'); ok('three are worth a word',s.drops?.n===3&&s.drops.too.length===0,s.drops); ok('since the first one',s.drops.for>=290000&&s.drops.for<330000,s.drops);
await back('w1',90000); ok('and also while it is gone',(await seen('w1')).drops?.n===3&&!(await seen('w1')).online);
await back('w1',3600000); await poll('w1'); ok('an hour off is a PC that was off, not a gap',(await row('w1')).n===3); ok('   and by then nothing is said any more',!(await seen('w1')).drops,(await seen('w1')).drops);
await back('w1',100000); await poll('w1'); ok('the count starts over after a calm half hour',(await row('w1')).n===1,await row('w1'));
await sql("UPDATE hosts SET gap_n=5, gap_at="+Date.now()+", gap_from="+(Date.now()-600000)+", ip='9.9.9.9' WHERE id='w1'"); await poll('w2'); await sql("UPDATE hosts SET gap_n=4, gap_at="+Date.now()+", gap_from="+(Date.now()-600000)+", ip='9.9.9.9' WHERE id='w2'");
await poll('w3'); await sql("UPDATE hosts SET gap_n=9, gap_at="+Date.now()+", gap_from="+Date.now()+", ip='8.8.8.8' WHERE id='w3'"); s=await seen('w1'); ok('two at the same place point at each other, a third elsewhere doesn\'t',s.drops.too.join()==='w2'&&(await seen('w3')).drops.too.length===0,s.drops);
if(hub){ const k=(await call('/api/host/hello',{tok:'hk',body:{id:'l1',name:'l1'}})).j; for(let i=0;i<3;i++){ const w=await line('l1'); hb(w,{first:true,name:'l1',info:{version:'0.4.1'}}); await sleep(400); w.close(); await sleep(400); await sql("UPDATE hosts SET gap_at = gap_at - 70000 WHERE id='l1'"); }
 s=await seen('l1'); ok('a line that breaks three times counts as well',s?.drops?.n===3,[s,await row('l1')]);
 let w=await line('l1'); hb(w,{first:true,name:'l1',info:{version:'0.4.1'}}); await sleep(300); await sql("UPDATE hosts SET last_seen = last_seen - 70000 WHERE id='l1'"); hb(w,{name:'l1',info:{version:'0.4.1',a:1}}); await sleep(300); ok('a quiet minute on an open line is normal',(await row('l1')).n===3,await row('l1'));
 // how busy a PC is doesn't go through the database, and is there all the same
 const raw=async()=>(await sql("SELECT info,last_seen FROM hosts WHERE id='l1'"))[0], say=(cpu,more={})=>hb(w,{version:'0.4.1',user:'mom',stats:{cpu,diskFreeGB:5},...more}); say(10); await sleep(300); let a=await raw(); for(const c of [20,30,77]) say(c); await sleep(400); let b=await raw();
 ok('numbers alone aren\'t written down',a.last_seen===b.last_seen&&a.info===b.info,[a,b]); s=await seen('l1'); ok('   and the dashboard has the newest',s.info.stats?.cpu===77&&s.info.user==='mom'&&s.online,s.info); say(78,{user:'dad'}); await sleep(400); b=await raw(); ok('   somebody else signing in is',JSON.parse(b.info).user==='dad'&&b.last_seen>a.last_seen,b);
 say(1,{user:'x'.repeat(3000),stats:{junk:'y'.repeat(20000)}}); await sleep(300); ok('   nonsense does no harm',(await seen('l1')).online); w.send(JSON.stringify({t:'hb',info:null})); w.send(JSON.stringify({t:'hb',info:[1]})); say(5); await sleep(400); ok('   nor does none',(await seen('l1')).info.stats?.cpu===5,(await seen('l1')).info);
 await sql("UPDATE hosts SET last_seen = last_seen - 500000 WHERE id='l1'"); w.close(); await sleep(600); s=await seen('l1'); ok('when it goes, it was last seen just now',s.age<60000,s.age); }
done();
