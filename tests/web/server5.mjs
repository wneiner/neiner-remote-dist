// the apps: published by the release script, signed, and handed to each PC with a signature it knows
import {call,login,sql,ok,done,sleep,B} from './lib.mjs'; import fs from 'fs'; import os from 'os'; import path from 'path'; import crypto from 'crypto'; import {execFileSync} from 'child_process';
const T=await login(), dir=fs.mkdtempSync(path.join(os.tmpdir(),'rel')), key=dir+'/key.pem', root=new URL('../../',import.meta.url).pathname; fs.writeFileSync(key,await (await fetch(B+'/_key')).text(),{mode:0o600});
const V=/\bversion\s*=\s*"([\d.]+)"/.exec(fs.readFileSync(root+'agent/main.go','utf8'))[1], exe=crypto.randomBytes(3e5), lin=crypto.randomBytes(4e5), sha=b=>crypto.createHash('sha256').update(b).digest('hex'), pub=crypto.createPublicKey(fs.readFileSync(key));
fs.writeFileSync(dir+'/neiner-remote.exe',exe); fs.writeFileSync(dir+'/neiner-remote-linux-amd64',lin); fs.writeFileSync(dir+'/manifest.json',JSON.stringify({version:V,sha256:sha(exe),sig:'OLDSIG'})+'\n'); fs.writeFileSync(dir+'/manifest-linux.json',JSON.stringify({version:'linux/'+V,sha256:sha(lin),sig:'OLDSIG'})+'\n');
const rel=(...a)=>{try{return execFileSync('bash',[root+'tools/release.sh','publish',...a],{env:{...process.env,KEY:key,URL:B,OUT:dir},encoding:'utf8'})}catch(e){return 'FAILED '+e.stdout+e.stderr}};
const man=async(av,q='')=>(await call('/api/agent/manifest'+q,{tok:'hk',headers:av?{'x-agent-version':av}:{}})), bin=async(av,q='')=>{const r=await fetch(B+'/api/agent/bin'+q,{headers:{authorization:'Bearer hk','x-agent-version':av}});return Buffer.from(await r.arrayBuffer())};
const signed=m=>crypto.verify(null,Buffer.from(`neiner-remote-update\n${m.version}\n${m.sha256}`),pub,Buffer.from(m.sig,'base64'));
ok('before anything is published there is none in KV',!(await man('9.9.9')).j?.sha256||(await man('9.9.9')).j.sha256!==sha(exe));
let o=rel('old'); ok('the release script publishes all four',(o.match(/"ok":true/g)||[]).length===4,o);
let m=(await man(V)).j; ok('a PC of today gets the new signature',m.version===V&&m.sha256===sha(exe)&&signed(m),m); ok('   and the file that belongs to it',(await bin(V)).equals(exe));
m=(await man('0.5.0')).j; ok('a PC that slept gets the old one',m.version===V&&m.sig==='OLDSIG',m); ok('   and the file that belongs to it',(await bin('0.5.0')).equals(exe));
ok('one from before 0.3.11 still gets nothing',(await man('0.3.10')).s===404); m=(await man(V,'?os=linux')).j; ok('Linux the same',m.version==='linux/'+V&&signed(m)&&(await bin(V,'?os=linux')).equals(lin),m); ok('   and the old one',(await man('0.4.6','?os=linux')).j.sig==='OLDSIG');
let r=await fetch(B+'/dl/neiner-remote-linux-amd64'); ok('the setup command of Linux gets its file',Buffer.from(await r.arrayBuffer()).equals(lin)&&r.status===200);
r=await fetch(B+'/api/installer?name=x',{headers:{authorization:'Bearer '+T}}); ok('a new PC gets the installer, with its size',Buffer.from(await r.arrayBuffer()).equals(exe)&&/^neiner-remote-setup-/.test(/filename="([^"]+)/.exec(r.headers.get('content-disposition'))[1])&&+r.headers.get('content-length')===exe.length,[...r.headers]);
ok('the dashboard knows the version',(await call('/api/release',{tok:T})).j.release.version===V);
// who doesn't hold the key
const priv=crypto.createPrivateKey(fs.readFileSync(key)), post=async(app,text,{at=Date.now(),k=priv,body=exe,say=text,size=body.length}={})=>(await call('/dl/publish?app='+app,{raw:body,headers:{'x-manifest':text,'x-time':String(at),'x-size':String(size),'x-sig':crypto.sign(null,Buffer.from(['neiner-remote-publish',app,say,size,at].join('\n')),k).toString('base64')}})).s, t=(v,f=exe)=>JSON.stringify({version:v,sha256:sha(f),sig:'x'});
const other=crypto.generateKeyPairSync('ed25519').privateKey; ok('signed by somebody else: no',await post('win',t('9.0.0'),{k:other})===403); ok('an hour old: no',await post('win',t('9.0.0'),{at:Date.now()-36e5})===403); ok('another manifest than the signed one: no',await post('win',t('9.0.0'),{say:t('8.0.0')})===403);
ok('no signature at all: no',(await call('/dl/publish?app=win',{raw:exe})).s===403); ok('an older version: no',await post('win',t('0.1.0'))===409); ok('Windows in the place of Linux: no',await post('linux',t('9.0.0'))===400); ok('another place: no',await post('evil',t('9.0.0'))===400); ok('nearly nothing in it: no',await post('win',t('9.0.0'),{body:Buffer.alloc(10)})===400); ok('odd version: no',await post('win',t('9.0.0; rm'))===400);
ok('half a file: no',await post('win',t('9.0.0'),{size:exe.length+5})===400);
ok('and nothing changed by all that',(await man(V)).j.version===V);
// the next version
const next=crypto.randomBytes(3e5); ok('a newer one goes in',await post('win',t('9.0.0',next),{body:next})===200); ok('   PCs of today get it',(await bin(V)).equals(next)&&(await man(V)).j.version==='9.0.0'); ok('   a PC that slept still takes the step in between',(await man('0.6.0')).j.version===V&&(await bin('0.6.0')).equals(exe));
done();
