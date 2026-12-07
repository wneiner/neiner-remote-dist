import { DatabaseSync } from "node:sqlite";
import worker from "./w.mjs";
const R=[]; const T=(n,c)=>R.push([n,!!c]);
const sq=new DatabaseSync(":memory:");
const mk=(s,a=[])=>({bind:(...x)=>mk(s,x),run:async()=>{sq.prepare(s).run(...a);return{};},all:async()=>({results:sq.prepare(s).all(...a)}),first:async()=>sq.prepare(s).get(...a)??null});
const DB={prepare:s=>mk(s),batch:async st=>{for(const s of st)await s.run();}};
globalThis.fetch=async()=>({ok:true,json:async()=>({iceServers:[]})});
// base "exe": MZ header + filler
const baseExe=new Uint8Array(2048); baseExe[0]=77; baseExe[1]=90; for(let i=2;i<2048;i++) baseExe[i]=i&255;
const R2={ store:new Map(), async get(k){ const v=this.store.get(k); if(!v) return null; return { body:v, async arrayBuffer(){ return v.buffer.slice(v.byteOffset,v.byteOffset+v.byteLength); }, async text(){ return new TextDecoder().decode(v); } }; } };
const base={DB,ADMIN_PASSWORD:"pw",HOST_KEY:"super-secret-host-key",AGENT:R2,UPDATE_PUBKEY:"PUBKEY123==",HELPER:"Wade"};
const noB={DB,ADMIN_PASSWORD:"pw",HOST_KEY:"super-secret-host-key"};
const tok=(await (await worker.fetch(new Request("https://remote.neinerbot.workers.dev/api/login",{method:"POST",headers:{"content-type":"application/json"},body:JSON.stringify({password:"pw"})}),base)).json()).token;
const get=async(path,auth,env=base)=>{const r=await worker.fetch(new Request("https://remote.neinerbot.workers.dev"+path,{headers:auth?{authorization:"Bearer "+auth}:{}}),env);return r;};

// auth gating
T("no auth -> 401", (await get("/api/installer?name=Mom","" )).status===401);
T("host token -> not served (404)", (await get("/api/installer?name=Mom","super-secret-host-key")).status===404);
// no bucket -> 404
T("admin, no AGENT bucket -> 404", (await get("/api/installer?name=Mom",tok,noB)).status===404);
// bucket but no object -> 404
T("admin, empty bucket -> 404", (await get("/api/installer?name=Mom",tok)).status===404);

// seed base exe
R2.store.set("neiner-remote.exe", baseExe);
const r=await get("/api/installer?name=Mom%20PC",tok);
T("admin + object -> 200", r.status===200);
T("octet-stream", (r.headers.get("content-type")||"").includes("octet-stream"));
T("filename slug in disposition", (r.headers.get("content-disposition")||"").includes("neiner-remote-mom-pc.exe"));
const out=new Uint8Array(await r.arrayBuffer());
// parse trailer: last 12 bytes = [len BE(4)][magic(8)]
const MAGIC=[0x4e,0x52,0x43,0x46,0x47,0x31,0x0a,0x00];
const foot=out.slice(out.length-12);
const magicOK=MAGIC.every((b,i)=>foot[4+i]===b);
T("trailer magic present", magicOK);
const dv=new DataView(out.buffer, out.byteOffset+out.length-12, 4);
const n=dv.getUint32(0,false);
T("trailer length sane", n>0 && n<out.length-12);
const jsonBytes=out.slice(out.length-12-n, out.length-12);
let cfg=null; try{ cfg=JSON.parse(new TextDecoder().decode(jsonBytes)); }catch{}
T("trailer json parses", !!cfg);
T("server = request origin", cfg && cfg.server==="https://remote.neinerbot.workers.dev");
T("key = HOST_KEY (server-side only)", cfg && cfg.key==="super-secret-host-key");
T("name carried", cfg && cfg.name==="Mom PC");
T("update_pubkey carried", cfg && cfg.update_pubkey==="PUBKEY123==");
T("helper carried", cfg && cfg.helper==="Wade");
// original exe bytes preserved at head
let headOK=true; for(let i=0;i<baseExe.length;i++) if(out[i]!==baseExe[i]) {headOK=false;break;}
T("base exe preserved at head", headOK);
T("total size = base + json + 12", out.length===baseExe.length+n+12);
// name sanitization: weird name still yields a slug and is capped
const r2=await get("/api/installer?name="+encodeURIComponent("  Dad's Laptop!! "),tok);
T("weird name -> 200", r2.status===200);
T("weird name slug", (r2.headers.get("content-disposition")||"").includes("neiner-remote-dad-s-laptop.exe"));
const out2=new Uint8Array(await r2.arrayBuffer());
const n2=new DataView(out2.buffer,out2.byteOffset+out2.length-12,4).getUint32(0,false);
const cfg2=JSON.parse(new TextDecoder().decode(out2.slice(out2.length-12-n2,out2.length-12)));
T("weird name trimmed in config", cfg2.name==="Dad's Laptop!!");
// empty name -> defaults to "My PC"
const r3=await get("/api/installer",tok);
const out3=new Uint8Array(await r3.arrayBuffer());
const n3=new DataView(out3.buffer,out3.byteOffset+out3.length-12,4).getUint32(0,false);
const cfg3=JSON.parse(new TextDecoder().decode(out3.slice(out3.length-12-n3,out3.length-12)));
T("empty name -> My PC", cfg3.name==="My PC");
// missing optional envs -> empty strings, still valid
const base2={DB,ADMIN_PASSWORD:"pw",HOST_KEY:"hk2",AGENT:R2};
const tok2=(await (await worker.fetch(new Request("https://x/api/login",{method:"POST",headers:{"content-type":"application/json"},body:JSON.stringify({password:"pw"})}),base2)).json()).token;
const r4=await worker.fetch(new Request("https://x/api/installer?name=PC",{headers:{authorization:"Bearer "+tok2}}),base2);
const out4=new Uint8Array(await r4.arrayBuffer());
const n4=new DataView(out4.buffer,out4.byteOffset+out4.length-12,4).getUint32(0,false);
const cfg4=JSON.parse(new TextDecoder().decode(out4.slice(out4.length-12-n4,out4.length-12)));
T("no UPDATE_PUBKEY -> empty string", cfg4.update_pubkey==="");
T("no HELPER -> empty string", cfg4.helper==="");

for(const [n,ok] of R) console.log((ok?"PASS  ":"FAIL  ")+n);
console.log(`\n${R.filter(x=>x[1]).length}/${R.length} passed`);
