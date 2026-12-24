// Installs from a setup code against the real server code (Cloudflare's runtime, on this
// machine) and checks the open line, the PC's own key, and recovery when the server goes away.
import { Miniflare } from "miniflare"; import fs from "fs"; import http from "http"; import { execFileSync } from "child_process";
const exe = process.argv[2], B = "http://127.0.0.1:8098"; let T = "", bad = 0;
const ok = (x, w) => { console.log((x ? "PASS  " : "FAIL  ") + w); if (!x) bad++; }, zz = (ms) => new Promise((r) => setTimeout(r, ms));
const now = () => performance.now(); // not the system clock: this test changes that one
const until = async (s, f) => { const t = now(); while (now() - t < s * 1000) { try { if (await f()) return now() - t || 1; } catch { /* not up yet */ } await zz(250); } return 0; };
http.createServer((q, r) => fs.createReadStream(exe).pipe(r)).listen(8097);
const src = fs.readFileSync("worker/worker.src.js", "utf8").replace("__CLIENT_HTML__", '""').replace("__TERM_JS__", '""').replace(/const RELEASE = "[^"]+"/, 'const RELEASE = "http://127.0.0.1:8097"');
const start = () => new Miniflare({ modules: true, script: src, port: 8098, host: "127.0.0.1", compatibilityDate: "2026-06-01", d1Databases: ["DB"], d1Persist: "./mfdata", durableObjectsPersist: "./mfdata", bindings: { ADMIN_PASSWORD: "pw", HOST_KEY: "hk", HELPER: "Wade" }, durableObjects: { HUB: { className: "Hub", useSQLite: true } } });
let mf = start(); await mf.ready;
const api = async (p, b) => { const r = await fetch(B + p, { method: b ? "POST" : "GET", headers: { authorization: "Bearer " + T, "content-type": "application/json" }, body: b && JSON.stringify(b) }); return { s: r.status, ...(await r.json()) }; };
T = (await api("/api/login", { password: "pw" })).token;
const r = await fetch(B + "/api/installer?name=Mom%20PC", { headers: { authorization: "Bearer " + T } }), f = `neiner-remote-setup-${r.headers.get("x-setup-code")} (1).exe`;
fs.writeFileSync(f, Buffer.from(await r.arrayBuffer()));
ok(fs.readFileSync(f).equals(fs.readFileSync(exe)), "the download is the released file, byte for byte");
const setup = () => { try { return execFileSync(f, ["install", "-server", B], { input: "\n", encoding: "utf8" }); } catch (e) { return "failed: " + e.stdout; } };
const out = setup(); console.log(out.trim()); ok(/All set! Wade can now help/.test(out), "installs with only the code in the file name");
const pc = async () => (await api("/api/hosts")).hosts?.find((h) => h.name === "Mom PC");
ok(await until(40, async () => (await pc())?.online), "shows up online under the name you gave it");
const cfg = JSON.parse(fs.readFileSync(process.env.ProgramData + "\\NeinerRemote\\config.json", "utf8")); ok(cfg.key.startsWith("pc1.") && !cfg.key.includes("hk") && cfg.update_pubkey.length === 44, "holds its own key, and the update key");
const id = (await pc()).id;
const round = async () => { const t = now(), { cmdId } = await api("/api/hosts/cmd", { id, cmd: "check-update" }); await until(15, async () => (await api("/api/hosts/cmdget", { cmdId })).status === "done"); return now() - t; };
await zz(2000); const ms = await round(); ok(ms < 1500, `a command goes there and back in ${Math.round(ms)} ms`);
let refused = 0, tries = 0; for (const e = now() + 100000; now() < e; await zz(4000)) { tries++; if ((await api("/api/client/connect", { host: id, opts: {} })).s !== 200) refused++; }
ok(!refused, `an idle PC can be connected to at any moment (${refused} of ${tries} refused over 100 s)`);
const clock = (h) => execFileSync("powershell", ["-NoProfile", "-Command", `Set-Date (Get-Date).AddHours(${h})`]), logText = () => fs.readFileSync(process.env.ProgramData + "\\NeinerRemote\\agent.log", "utf8");
try { execFileSync("powershell", ["-NoProfile", "-Command", "Stop-Service vmictimesync, w32time -Force"]); } catch { /* not there */ } // or the machine's host puts the clock right again
clock(-2); await zz(20000); const late = await round(); ok(late < 5000 && /clock was set back/.test(logText()), `the PC's clock goes back two hours: noticed, and still reachable (${Math.round(late)} ms)`); clock(2); await zz(12000);
T = (await api("/api/login", { password: "pw" })).token; ok((await round()) < 5000, "and forward again");
let t = Date.now(); await mf.dispose(); await zz(25000); mf = start(); await mf.ready; T = (await api("/api/login", { password: "pw" })).token;
const back = await until(60, async () => { const { cmdId } = await api("/api/hosts/cmd", { id, cmd: "check-update" }); await zz(1500); return (await api("/api/hosts/cmdget", { cmdId })).status === "done"; });
ok(back, `server gone for 25 s: working again ${Math.round(back / 1000)} s after it returned`);
const file = () => JSON.parse(fs.readFileSync(process.env.ProgramData + "\\NeinerRemote\\config.json", "utf8")); const was = file(); await api("/api/me", { name: "Wade N" });
const named = await until(120, () => file().helper === "Wade N"), is = file(), diff = Object.keys({ ...was, ...is }).filter((k) => k !== "helper" && JSON.stringify(was[k]) !== JSON.stringify(is[k]));
for (const k of diff) console.log("  differs:", k, String(was[k]).replace(/[^.]{12,}/g, (x) => x.slice(0, 6) + "…"), "->", String(is[k]).replace(/[^.]{12,}/g, (x) => x.slice(0, 6) + "…"));
ok(named && !diff.length, `a new helper name reaches the PC in ${Math.round(named / 1000)} s, and nothing else in its settings changes`);
ok(await until(40, async () => /for "Mom PC"/.test(logText().split("helper name: now")[1] || "") && (await round()) < 5000), "it starts over with the name by itself, and answers");
const code = r.headers.get("x-setup-code"), other = await fetch(B + "/api/enroll", { method: "POST", body: JSON.stringify({ code, id: "someone-else" }) }); ok(other.status === 403, "the used code is worthless on another PC");
ok(/All set!/.test(setup()), "running setup again on the same PC works"); ok(await until(40, async () => (await pc())?.online && (await round()) < 5000), "and it comes back");
await api("/api/hosts/forget", { id }); await zz(20000); ok(!(await pc()), "removed from the dashboard stays removed");
await mf.dispose(); process.exit(bad);
