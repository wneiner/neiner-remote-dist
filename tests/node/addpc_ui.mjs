import { chromium } from "playwright";
import { serve } from "./serve.mjs";
import { readFileSync } from "node:fs";
const stubs = readFileSync("./stubs.js","utf8");
const srv = await serve(); const BASE="http://127.0.0.1:"+srv.port+"/";
const R=[]; const T=(n,c)=>R.push([n,!!c]);
const b = await chromium.launch();
const ctx = await b.newContext({ viewport:{width:1440,height:900} });
const pg = await ctx.newPage();
const errs=[]; pg.on("pageerror",e=>errs.push(e.message));
await pg.addInitScript(stubs);
await pg.addInitScript(()=>{ try{ localStorage.setItem("nr.v1.auth", JSON.stringify("1799999999999.sig")); localStorage.setItem("nr.v1.coach","true"); }catch{} window.__dl=[]; });
let installerHit=null;
await pg.route("**/api/**", async (route)=>{
  const u=new URL(route.request().url()); const p=u.pathname;
  if(p==="/api/installer"){ installerHit=u.search; return route.fulfill({status:200,headers:{"content-type":"application/octet-stream","content-disposition":'attachment; filename="neiner-remote-mom-pc.exe"'},body:Buffer.from([77,90,1,2,3])}); }
  const send=(o,s=200)=>route.fulfill({status:s,contentType:"application/json",body:JSON.stringify(o)});
  if(p==="/api/hosts") return send({hosts:[]});
  if(p==="/api/ice") return send({iceServers:[]});
  return send({ok:true});
});
await pg.goto(BASE); await pg.waitForTimeout(250);
T("hosts screen visible (pre-authed)", await pg.evaluate(()=>!document.getElementById("hosts").hidden));
T("Add a PC button present", await pg.evaluate(()=>!!document.getElementById("addpc")));
await pg.evaluate(()=>document.getElementById("addpc").click());
await pg.waitForFunction(()=>document.getElementById("addpcDlg").open,null,{timeout:8000}).catch(()=>{});
T("dialog opens", await pg.evaluate(()=>document.getElementById("addpcDlg").open));
// truly-empty submit: native "required" blocks it (no fetch, dialog stays open)
await pg.evaluate(()=>document.getElementById("addpcForm").requestSubmit());
await pg.waitForTimeout(150);
T("empty name does not fetch (native required)", installerHit===null);
T("dialog stays open on empty", await pg.evaluate(()=>document.getElementById("addpcDlg").open));
// whitespace-only name: our own guard shows the inline error
await pg.evaluate(()=>{ document.getElementById("addpcName").value="   "; document.getElementById("addpcForm").requestSubmit(); });
await pg.waitForTimeout(150);
T("whitespace name shows inline error", await pg.evaluate(()=>!document.getElementById("addpcErr").hidden));
T("no fetch on whitespace name", installerHit===null);
// capture anchor downloads
await pg.evaluate(()=>{ HTMLAnchorElement.prototype.click=function(){ if(this.download) window.__dl.push(this.download); }; });
await pg.evaluate(()=>{ document.getElementById("addpcName").value="Mom PC"; document.getElementById("addpcForm").requestSubmit(); });
await pg.waitForFunction(()=>!document.getElementById("addpcDlg").open,null,{timeout:8000}).catch(()=>{});
T("installer fetched with name param", !!installerHit && installerHit.includes("name=Mom%20PC"));
T("download triggered with slug filename", await pg.evaluate(()=>window.__dl.some(n=>n==="neiner-remote-mom-pc.exe")));
T("dialog closed after success", await pg.evaluate(()=>!document.getElementById("addpcDlg").open));
T("no page errors", errs.length===0);
await b.close(); srv.close();
for(const [n,ok] of R) console.log((ok?"PASS  ":"FAIL  ")+n);
console.log(`\n${R.filter(x=>x[1]).length}/${R.length} passed`);
process.exit(R.every(x=>x[1])?0:1);
