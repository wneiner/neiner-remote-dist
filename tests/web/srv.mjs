// The real server code on Cloudflare's own runtime, on this machine: http://127.0.0.1:8790 (8791 direct).
// /_push shows the alerts the server sent (nothing leaves this machine), /_pushmode/410 makes them fail that way.
// /_sql runs a query, /_rel and /_man stand in for the GitHub release. NOHUB=1 leaves the open lines out.
// REL_EXE and REL_MAN are files to hand out as that release, REL_DIR a folder with its files by name. PUBKEY is the key that signs it.
// TURN_ADDR=10.0.0.1:3478 hands out a relay at that address (user u, password p).
import {Miniflare,Response as MR,fetch as mfetch} from 'miniflare'; import fs from 'fs'; import http from 'http'; import nodeCrypto from 'crypto'; import {fileURLToPath} from 'url';
const D=fileURLToPath(new URL('../../worker/',import.meta.url));
const src=()=>fs.readFileSync(D+'worker.src.js','utf8').replace('__CLIENT_HTML__',()=>JSON.stringify(fs.readFileSync(D+'client.html','utf8'))).replace('__TERM_JS__',()=>JSON.stringify(fs.readFileSync(D+'term.js','utf8'))).replace('https://github.com/wneiner/neiner-remote-dist/releases/latest/download','http://127.0.0.1:8790/_rel');
const pushes=[]; let pushMode=201;
const outboundService=async(req)=>{ if(new URL(req.url).protocol!=='https:') return mfetch(req); if(process.env.TURN_ADDR&&req.url.startsWith('https://rtc.live.cloudflare.com/')) return MR.json({iceServers:{urls:['turn::3478','nonsense','turn:'+process.env.TURN_ADDR+'?transport=udp'],username:'u',credential:'p'}}); if(pushMode===0){await new Promise(r=>setTimeout(r,9000));return new MR('x')} pushes.push({url:req.url,h:Object.fromEntries(req.headers),b:Buffer.from(await req.arrayBuffer()).toString('base64')}); return new MR('x',{status:pushMode||201}); };
const updKey=nodeCrypto.generateKeyPairSync('ed25519'); // stands in for the key that signs updates
const mf=new Miniflare({kvNamespaces:['FILES'],modules:true,outboundService,script:src(),port:8791,host:'127.0.0.1',compatibilityDate:'2026-06-01',d1Databases:['DB'],bindings:{ADMIN_PASSWORD:'pw',HOST_KEY:'hk',HELPER:'Wade',UPDATE_PUBKEY:updKey.publicKey.export({type:'spki',format:'der'}).subarray(-32).toString('base64'),...(process.env.TURN_ADDR?{TURN_KEY_ID:'x',TURN_KEY_TOKEN:'y'}:{})},durableObjects:process.env.NOHUB?{}:{HUB:{className:'Hub',useSQLite:true}}});
await mf.ready; const db=await mf.getD1Database('DB');
http.createServer(async(q,r)=>{try{const ch=[];for await(const c of q)ch.push(c);
 if(q.url.startsWith('/_rel/')&&process.env.REL_DIR){const f=process.env.REL_DIR+'/'+q.url.slice(6).replace(/[^\w.-]/g,'');if(fs.existsSync(f))r.end(fs.readFileSync(f));else{r.statusCode=404;r.end()}return}
 if(q.url==='/_rel/manifest.json'&&process.env.REL_MAN){r.end(fs.readFileSync(process.env.REL_MAN));return}
 if(q.url.startsWith('/_rel/')){r.end(process.env.REL_EXE?fs.readFileSync(process.env.REL_EXE):Buffer.alloc(300000,7));return}
 if(q.url==='/_key'){r.end(updKey.privateKey.export({type:'pkcs8',format:'pem'}));return}
 if(q.url==='/_push'){r.end(JSON.stringify(pushes.splice(0)));return}
 if(q.url.startsWith('/_pushmode/')){pushMode=+q.url.split('/')[2];r.end('ok');return}
 if(q.url==='/_man'){r.end(JSON.stringify({version:'9.8.7',sha256:'a',sig:'b'}));return}
 if(q.url==='/_sql'){r.end(JSON.stringify((await db.prepare(Buffer.concat(ch).toString()).all()).results));return}
 const h={...q.headers,'cf-connecting-ip':'9.9.9.9'};delete h['content-length'];delete h.connection;delete h.host;delete h.expect;const R=await mf.dispatchFetch('http://localhost:8790'+q.url,{method:q.method,headers:h,body:['GET','HEAD'].includes(q.method)?undefined:Buffer.concat(ch)});
 const o=Object.fromEntries(R.headers);delete o['content-encoding'];delete o['transfer-encoding'];r.writeHead(R.status,o);r.end(Buffer.from(await R.arrayBuffer()))}catch(e){r.statusCode=500;r.end(String(e.stack))}}).listen(8790); console.log('up');
