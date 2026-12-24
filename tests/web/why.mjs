// Prints the script behind "Find out why" for a time, so that a real Windows can run it.
import fs from 'node:fs';
const s=fs.readFileSync(new URL('../../worker/client.html',import.meta.url),'utf8'),i=s.indexOf('const whyScript = '),j=s.indexOf('// The first line for people',i);
process.stdout.write(new Function(s.slice(i,j)+';return whyScript')()(process.argv[2]||''));
