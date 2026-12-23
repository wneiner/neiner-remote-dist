import WS from 'ws';
export const B='http://127.0.0.1:8790', D='http://127.0.0.1:8791'; export {WS};
export const sleep=ms=>new Promise(r=>setTimeout(r,ms));
export const sql=async q=>{const r=await fetch(B+'/_sql',{method:'POST',body:q});const t=await r.text();try{return JSON.parse(t)}catch{throw new Error(t)}};
export async function call(path,{tok='',body,method,ip,raw,base=B,headers={}}={}){
  const r=await fetch(base+path,{method:method||(body===undefined&&raw===undefined?'GET':'POST'),headers:{authorization:'Bearer '+tok,'content-type':'application/json',...headers},body:raw!==undefined?raw:body===undefined?undefined:JSON.stringify(body)});
  const t=await r.text();let j=null;try{j=JSON.parse(t)}catch{} return {s:r.status,j,t,h:r.headers};}
export async function login(){const r=await call('/api/login',{body:{password:'pw'}});return r.j.token}
let P=0,F=0; export const ok=(n,c,x='')=>{c?P++:F++;console.log((c?'PASS ':'FAIL ')+n+(c?'':'   '+(typeof x==='string'?x:JSON.stringify(x)).slice(0,300)))}; export const done=()=>{console.log(`\n${P} pass, ${F} fail`);process.exit(F?1:0)};
export const line=(id,key='hk',base='ws://127.0.0.1:8791')=>new Promise((res,rej)=>{const w=new WS(base+'/api/host/ws?id='+id,{headers:{authorization:'Bearer '+key}});w.msgs=[];w.on('message',m=>{m=String(m);if(m!=='pong')w.msgs.push(JSON.parse(m))});w.on('open',()=>res(w));w.on('error',rej);w.on('close',c=>{w.dead=c})});
export const hb=(w,info={version:'0.3.15'},extra={})=>w.send(JSON.stringify({t:'hb',name:'PC',info,...extra}));
