import { DatabaseSync } from "node:sqlite";
import worker from "./w.mjs";
const R=[]; const T=(n,c)=>R.push([n,!!c]);
const sq=new DatabaseSync(":memory:");
const mk=(s,a=[])=>({bind:(...x)=>mk(s,x),run:async()=>{sq.prepare(s).run(...a);return{};},all:async()=>({results:sq.prepare(s).all(...a)}),first:async()=>sq.prepare(s).get(...a)??null});
const DB={prepare:s=>mk(s),batch:async st=>{for(const s of st)await s.run();}};
// fetch stub: serves a fake binary for the drive url, 404 otherwise
let fetchedUrl=null;
globalThis.fetch=async(u)=>{ fetchedUrl=String(u); if(String(u).includes("drive.google.com")) return { ok:true, status:200, body:new Uint8Array([77,90,9,9]) }; return { ok:false, status:404, body:null }; };
const base={DB,ADMIN_PASSWORD:"pw",HOST_KEY:"hk"};
const login=async()=> (await (await worker.fetch(new Request("https://x/api/login",{method:"POST",headers:{"content-type":"application/json"},body:JSON.stringify({password:"pw"})}),base)).json()).token;
const tok=await login();
const call=async(path,opts={})=>{ const h={"content-type":"application/json"}; if(opts.auth) h.authorization="Bearer "+opts.auth; return worker.fetch(new Request("https://x"+path,{method:opts.method||"GET",headers:h,body:opts.body?JSON.stringify(opts.body):undefined}),base); };

const MANIFEST={version:"0.3.5",sha256:"14a91460ff6ddc85442307270e625d9990fa1365eedda1578270650543a2bd9d",sig:"6bJ87bsdYrOuRnCbf/Hx3u7urpWiVjBe+zQ8w+1ZXBXRto+9TOAfaQnCBUfdWUwc2WdOJC2Q22el1dNBvC5ZAg=="};
const BINURL="https://drive.google.com/uc?export=download&id=ABC123";

// no release yet -> manifest 404 for host
T("host manifest 404 before publish", (await call("/api/agent/manifest",{auth:"hk"})).status===404);
// publish requires admin (client token); host token should not publish (host block has no /api/release)
T("host token cannot publish", (await call("/api/release",{method:"POST",auth:"hk",body:{...MANIFEST,bin_url:BINURL}})).status!==200);
// bad inputs
T("reject bad version", (await call("/api/release",{method:"POST",auth:tok,body:{version:"x",sha256:MANIFEST.sha256,sig:MANIFEST.sig,bin_url:BINURL}})).status===400);
T("reject bad sha", (await call("/api/release",{method:"POST",auth:tok,body:{version:"0.3.5",sha256:"zz",sig:MANIFEST.sig,bin_url:BINURL}})).status===400);
T("reject http bin_url", (await call("/api/release",{method:"POST",auth:tok,body:{...MANIFEST,bin_url:"http://insecure/x"}})).status===400);
// publish
const pub=await call("/api/release",{method:"POST",auth:tok,body:{...MANIFEST,bin_url:BINURL}});
T("publish ok", pub.status===200);
// read back (admin)
const rel=await (await call("/api/release",{auth:tok})).json();
T("read release version", rel.release?.version==="0.3.5");
T("read release bin_url", rel.release?.bin_url===BINURL);
T("read release omits sig", rel.release?.sig===undefined);
// host manifest now served from D1, matches signed values
const mr=await call("/api/agent/manifest",{auth:"hk"});
T("host manifest 200 after publish", mr.status===200);
const mj=await mr.json();
T("manifest version", mj.version==="0.3.5");
T("manifest sha256", mj.sha256===MANIFEST.sha256);
T("manifest sig", mj.sig===MANIFEST.sig);
// host bin proxies the drive url
const br=await call("/api/agent/bin",{auth:"hk"});
T("host bin 200", br.status===200);
T("bin fetched from drive url", fetchedUrl===BINURL);
T("bin is octet-stream", (br.headers.get("content-type")||"").includes("octet-stream"));
// client token cannot reach host-only agent endpoints
T("client token manifest -> 404 (host-only)", (await call("/api/agent/manifest",{auth:tok})).status===404);
// no auth
T("no auth release -> 401", (await call("/api/release",{})).status===401);

for(const [n,ok] of R) console.log((ok?"PASS  ":"FAIL  ")+n);
console.log(`\n${R.filter(x=>x[1]).length}/${R.length} passed`);
process.exit(R.every(x=>x[1])?0:1);
