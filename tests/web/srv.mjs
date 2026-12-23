// The real server code on Cloudflare's own runtime, on this machine: http://127.0.0.1:8790 (8791 direct).
// /_sql runs a query, /_rel and /_man stand in for the GitHub release. NOHUB=1 leaves the open lines out.
import {Miniflare} from 'miniflare'; import fs from 'fs'; import http from 'http';
const D=new URL('../../worker/',import.meta.url).pathname;
const src=()=>fs.readFileSync(D+'worker.src.js','utf8').replace('__CLIENT_HTML__',()=>JSON.stringify(fs.readFileSync(D+'client.html','utf8'))).replace('https://github.com/wneiner/neiner-remote-dist/releases/latest/download','http://127.0.0.1:8790/_rel');
const mf=new Miniflare({modules:true,script:src(),port:8791,host:'127.0.0.1',compatibilityDate:'2026-06-01',d1Databases:['DB'],bindings:{ADMIN_PASSWORD:'pw',HOST_KEY:'hk',HELPER:'Wade'},durableObjects:process.env.NOHUB?{}:{HUB:{className:'Hub',useSQLite:true}}});
await mf.ready; const db=await mf.getD1Database('DB');
http.createServer(async(q,r)=>{try{const ch=[];for await(const c of q)ch.push(c);
 if(q.url.startsWith('/_rel/')){r.end(Buffer.alloc(300000,7));return}
 if(q.url==='/_man'){r.end(JSON.stringify({version:'9.8.7',sha256:'a',sig:'b'}));return}
 if(q.url==='/_sql'){r.end(JSON.stringify((await db.prepare(Buffer.concat(ch).toString()).all()).results));return}
 const h={...q.headers,'cf-connecting-ip':'9.9.9.9'};delete h['content-length'];delete h.connection;delete h.host;const R=await mf.dispatchFetch('http://localhost:8790'+q.url,{method:q.method,headers:h,body:['GET','HEAD'].includes(q.method)?undefined:Buffer.concat(ch)});
 const o=Object.fromEntries(R.headers);delete o['content-encoding'];delete o['transfer-encoding'];r.writeHead(R.status,o);r.end(Buffer.from(await R.arrayBuffer()))}catch(e){r.statusCode=500;r.end(String(e.stack))}}).listen(8790); console.log('up');
