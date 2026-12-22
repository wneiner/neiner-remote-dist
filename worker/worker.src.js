// neiner//remote signaling Worker (v0.2).
// Bindings (Settings -> Variables and Secrets / Bindings):
//   DB              D1 database binding (required)
//   ADMIN_PASSWORD  secret: password for the browser console (required)
//   HOST_KEY        secret: shared key the host agents use (required)
//   TURN_KEY_ID     optional: Cloudflare Realtime TURN key id
//   TURN_KEY_TOKEN  optional secret: Cloudflare Realtime TURN API token
//   AGENT           optional: R2 bucket used for updates only if no release is set
//   UPDATE_PUBKEY   optional: overrides the built-in update public key in installers
//   HELPER          optional: name shown on the host's screen as who can help (e.g. "Wade")
// Signaling is a D1-backed mailbox with long polling: no Durable Objects, no wrangler.
// Media never touches the Worker: it flows browser <-> host over WebRTC (DTLS-SRTP).

const CLIENT_HTML = __CLIENT_HTML__;

const RELEASE = "https://github.com/wneiner/neiner-remote-dist/releases/latest/download";
// Public half of the update signing key: PCs only install updates signed with the private half.
const UPDATE_PUBKEY = "YlZaMzbL2k7C7Gu9o4ZFKESxXKeaHJejZQG10E8SKQU=";
const enc = new TextEncoder();
const json = (v, status = 200) =>
  new Response(JSON.stringify(v), { status, headers: { "content-type": "application/json", "cache-control": "no-store" } });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const ONLINE_MS = 45000; // host long-polls every ~12s; 45s tolerates a couple of missed polls

let schemaReady = false;
async function ensureSchema(db) {
  if (schemaReady) return;
  // Fresh isolate: one cheap probe of the newest columns instead of re-running all
  // the DDL, which alone could blow the free plan's 10 ms CPU limit.
  try {
    await db.prepare("SELECT (SELECT ip FROM hosts LIMIT 1), (SELECT alias FROM hosts LIMIT 1), (SELECT manifest_url FROM release LIMIT 1), (SELECT id FROM cmds LIMIT 1), (SELECT id FROM chat LIMIT 1), (SELECT id FROM msgs LIMIT 1), (SELECT n FROM authfail LIMIT 1)").first();
    schemaReady = true;
    return;
  } catch { /* missing table or column: build it below */ }
  await db.batch([
    db.prepare("CREATE TABLE IF NOT EXISTS hosts (id TEXT PRIMARY KEY, name TEXT, info TEXT, last_seen INTEGER)"),
    db.prepare("CREATE TABLE IF NOT EXISTS msgs (id INTEGER PRIMARY KEY AUTOINCREMENT, box TEXT NOT NULL, body TEXT NOT NULL, created INTEGER NOT NULL)"),
    db.prepare("CREATE INDEX IF NOT EXISTS msgs_box ON msgs (box, id)"),
    db.prepare("CREATE TABLE IF NOT EXISTS authfail (ip TEXT PRIMARY KEY, n INTEGER, until INTEGER)"),
    db.prepare("CREATE TABLE IF NOT EXISTS chat (id INTEGER PRIMARY KEY AUTOINCREMENT, host TEXT NOT NULL, who TEXT NOT NULL, body TEXT NOT NULL, created INTEGER NOT NULL)"),
    db.prepare("CREATE INDEX IF NOT EXISTS chat_host ON chat (host, id)"),
    db.prepare("CREATE TABLE IF NOT EXISTS release (id INTEGER PRIMARY KEY CHECK (id = 1), version TEXT, sha256 TEXT, sig TEXT, bin_url TEXT, updated INTEGER)"),
    // Tile commands: the dashboard queues an action, the PC picks it up on its
    // next check-in (no session needed) and posts the result back.
    db.prepare("CREATE TABLE IF NOT EXISTS cmds (id INTEGER PRIMARY KEY AUTOINCREMENT, host TEXT NOT NULL, cmd TEXT NOT NULL, arg TEXT, status TEXT NOT NULL, result TEXT, created INTEGER NOT NULL, done INTEGER)"),
    db.prepare("CREATE INDEX IF NOT EXISTS cmds_host ON cmds (host, id)"),
  ]);
  // manifest_url: when set, the signed manifest is fetched from there (e.g. a
  // GitHub release's latest/download/manifest.json) instead of the D1 columns,
  // so a CI pipeline can publish releases with no dashboard step.
  try { await db.prepare("ALTER TABLE release ADD COLUMN manifest_url TEXT").run(); } catch { /* exists */ }
  // alias: a console-set display name that survives the host re-registering its
  // own name on every poll. Added by migration so existing databases get it.
  try { await db.prepare("ALTER TABLE hosts ADD COLUMN alias TEXT").run(); } catch { /* column already exists */ }
  // ip: last public IP a PC checked in from, so update offers can be gated to
  // networks whose PCs all run the self-healing updater (0.3.11+).
  try { await db.prepare("ALTER TABLE hosts ADD COLUMN ip TEXT").run(); } catch { /* exists */ }
  schemaReady = true;
}

// ---------------------------------------------------------------- auth
async function hmac(secret, data) {
  const key = await crypto.subtle.importKey("raw", enc.encode(secret), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
  const sig = await crypto.subtle.sign("HMAC", key, enc.encode(data));
  return btoa(String.fromCharCode(...new Uint8Array(sig))).replace(/[+/=]/g, (c) => ({ "+": "-", "/": "_", "=": "" })[c]);
}
function safeEqual(a, b) {
  if (typeof a !== "string" || typeof b !== "string" || a.length !== b.length) return false;
  let r = 0;
  for (let i = 0; i < a.length; i++) r |= a.charCodeAt(i) ^ b.charCodeAt(i);
  return r === 0;
}
// Bumping the TOKEN_GEN variable in the dashboard revokes every outstanding client token.
const sessionSecret = (env) => "nr1|" + env.ADMIN_PASSWORD + "|" + env.HOST_KEY + "|" + (env.TOKEN_GEN || "1");
async function makeToken(env) {
  const exp = Date.now() + 7 * 864e5; // 7 days, then re-login; bump TOKEN_GEN to revoke sooner
  return exp + "." + (await hmac(sessionSecret(env), "client|" + exp));
}
async function clientOK(req, env) {
  const t = (req.headers.get("authorization") || "").replace(/^Bearer /, "");
  const parts = t.split(".");
  if (parts.length !== 2) return false; // reject malformed / extra-segment tokens
  const [exp, sig] = parts;
  if (!/^\d{1,15}$/.test(exp) || !sig || +exp < Date.now()) return false; // numeric, in-range, unexpired
  return safeEqual(sig, await hmac(sessionSecret(env), "client|" + exp));
}
// A session capability bound to one sid: the client must present it to poll/send on that session,
// so a valid console token alone cannot read or inject into a session it did not create.
const sidToken = (env, sid) => hmac(sessionSecret(env), "sid|" + sid);
const hostOK = (req, env) => safeEqual((req.headers.get("authorization") || "").replace(/^Bearer /, ""), env.HOST_KEY || "\0");

// ---------------------------------------------------------------- mailbox
async function put(db, box, body) {
  // Flood guard: a healthy session uses a handful of messages. Drop once a box is saturated
  // so an authenticated caller can't balloon D1 (the 2-minute sweep reclaims the rest).
  const c = await db.prepare("SELECT count(*) AS n FROM msgs WHERE box = ?").bind(box).first();
  if (c && c.n >= 200) return;
  await db.prepare("INSERT INTO msgs (box, body, created) VALUES (?, ?, ?)").bind(box, JSON.stringify(body), Date.now()).run();
}
// Long poll: check the box every `every` ms for up to `wait` ms. Rows are claimed atomically
// (DELETE ... RETURNING) so two pollers on one box can never both receive a message.
// Query budget per invocation stays under 45 (free plan allows 50).
async function take(db, box, wait, every) {
  const end = Date.now() + wait;
  const maxLoops = Math.min(40, Math.ceil(wait / every));
  for (let i = 0; i < maxLoops; i++) {
    const peek = await db.prepare("SELECT 1 FROM msgs WHERE box = ? LIMIT 1").bind(box).first();
    if (peek) {
      const { results } = await db
        .prepare("DELETE FROM msgs WHERE id IN (SELECT id FROM msgs WHERE box = ?1 ORDER BY id LIMIT 50) RETURNING id, body, created")
        .bind(box)
        .all();
      if (results.length) {
        const now = Date.now();
        return results.sort((a, b) => a.id - b.id).map((r) => ({ ...JSON.parse(r.body), age: now - r.created }));
      }
    }
    if (Date.now() + every > end) break;
    await sleep(every);
  }
  return [];
}

// ---------------------------------------------------------------- ICE
let iceCache = null; // { at, list } per isolate; TURN credentials live 24h, we refresh after 6h
async function iceServers(env) {
  if (iceCache && Date.now() - iceCache.at < 6 * 3600e3) return iceCache.list;
  const list = [{ urls: ["stun:stun.cloudflare.com:3478"] }];
  let turnWanted = false, turnOK = false;
  if (env.TURN_KEY_ID && env.TURN_KEY_TOKEN) {
    turnWanted = true;
    try {
      const r = await fetch(`https://rtc.live.cloudflare.com/v1/turn/keys/${env.TURN_KEY_ID}/credentials/generate-ice-servers`, {
        method: "POST",
        headers: { authorization: "Bearer " + env.TURN_KEY_TOKEN, "content-type": "application/json" },
        body: JSON.stringify({ ttl: 86400 }),
      });
      if (r.ok) {
        const j = await r.json();
        const servers = Array.isArray(j.iceServers) ? j.iceServers : [j.iceServers];
        for (const s of servers) {
          const urls = [].concat(s.urls || []).filter((u) => !/:53(\?|$)/.test(u)); // browsers block port 53
          if (urls.length) { list.push({ ...s, urls }); turnOK = true; }
        }
      }
    } catch (e) {}
  }
  // Don't cache a STUN-only list when TURN was configured but its fetch failed: a transient
  // outage would otherwise disable relay for 6h. Serve this result, retry next call.
  if (!turnWanted || turnOK) iceCache = { at: Date.now(), list };
  return list;
}

// ---------------------------------------------------------------- routes
export default {
  async fetch(req, env, ctx) {
    const url = new URL(req.url);
    const p = url.pathname;
    if (req.method === "GET" && (p === "/" || p === "/index.html"))
      return new Response(CLIENT_HTML, {
        headers: {
          "content-type": "text/html; charset=utf-8",
          "cache-control": "no-store",
          "x-frame-options": "DENY",
          "x-content-type-options": "nosniff",
          "referrer-policy": "no-referrer",
          // The page is one inline script and inline styles; it talks only to this origin
          // (signaling) plus https/wss (WebRTC/TURN). No external scripts, no framing.
          "content-security-policy":
            "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; " +
            "img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self' https: wss:; " +
            "font-src 'self'; form-action 'none'; frame-ancestors 'none'; base-uri 'none'",
        },
      });
    if (!p.startsWith("/api/")) return new Response("not found", { status: 404 });
    if (!env.DB) return json({ error: "D1 binding DB is missing" }, 500);
    if (!env.ADMIN_PASSWORD || !env.HOST_KEY) return json({ error: "ADMIN_PASSWORD and HOST_KEY must be set" }, 500);
    await ensureSchema(env.DB);
    const db = env.DB;
    const body = req.method === "POST" ? await req.json().catch(() => ({})) : {};
    if (req.method === "POST" && JSON.stringify(body).length > (p === "/api/host/cmdresult" ? 200000 : 16384)) return json({ error: "request too large" }, 413);

    // ---- browser
    if (p === "/api/login" && req.method === "POST") {
      // Best-effort per-IP throttle: the response delay alone doesn't slow a parallel
      // attacker (Workers run concurrently). 5 free tries so a typo never locks the owner
      // out; after that an escalating lock blocks sustained guessing. A strong password
      // remains the real gate.
      const ip = req.headers.get("cf-connecting-ip") || "?";
      const now = Date.now();
      const row = await db.prepare("SELECT n, until FROM authfail WHERE ip = ?").bind(ip).first();
      if (row && row.until > now) {
        await sleep(1200);
        return json({ error: "too many attempts, wait a moment" }, 429);
      }
      if (!safeEqual(String(body.password || ""), env.ADMIN_PASSWORD)) {
        const n = (row?.n || 0) + 1;
        const until = n >= 5 ? now + Math.min((n - 3) * (n - 3) * 1000, 300000) : 0; // >=4s, escalating, cap 5min
        await db.prepare("INSERT INTO authfail (ip, n, until) VALUES (?1,?2,?3) ON CONFLICT(ip) DO UPDATE SET n=?2, until=?3").bind(ip, n, until).run();
        await sleep(1200);
        return json({ error: "wrong password" }, 401);
      }
      if (row) await db.prepare("DELETE FROM authfail WHERE ip = ?").bind(ip).run();
      return json({ token: await makeToken(env) });
    }
    const isHost = hostOK(req, env);
    const isClient = !isHost && (await clientOK(req, env));
    if (!isHost && !isClient) return json({ error: "unauthorized" }, 401);

    if (p === "/api/ice") return json({ iceServers: await iceServers(env) });

    if (isClient) {
      if (p === "/api/hosts") {
        const { results } = await db.prepare("SELECT id, name, alias, info, last_seen FROM hosts ORDER BY COALESCE(NULLIF(alias,''), name) COLLATE NOCASE").all();
        const now = Date.now();
        return json({
          hosts: results.map((h) => {
            const age = Math.max(0, now - h.last_seen);
            return { id: h.id, name: (h.alias && h.alias.trim()) || h.name, realName: h.name, info: JSON.parse(h.info || "{}"), online: age < ONLINE_MS, age };
          }),
        });
      }
      // Tile actions: queue a command for a PC, and read recent results.
      if (p === "/api/hosts/cmd" && req.method === "POST") {
        const allowed = ["captest", "stats", "lock", "message", "reboot", "shutdown", "logoff", "restart-agent", "check-update", "getlog", "run", "processes", "kill", "services"];
        const cmd = String(body.cmd || "");
        if (!body.id || !allowed.includes(cmd)) return json({ error: "bad command" }, 400);
        const arg = body.arg == null ? null : String(body.arg).slice(0, 4000);
        const r = await db.prepare("INSERT INTO cmds (host, cmd, arg, status, created) VALUES (?1, ?2, ?3, 'queued', ?4) RETURNING id")
          .bind(String(body.id), cmd, arg, Date.now()).first();
        return json({ ok: true, cmdId: r.id });
      }
      if (p === "/api/hosts/cmds") {
        const hid = String(url.searchParams.get("id") || body.id || "");
        const { results } = await db.prepare("SELECT id, cmd, arg, status, result, created, done FROM cmds WHERE host = ? ORDER BY id DESC LIMIT 20").bind(hid).all();
        return json({ cmds: results });
      }
      if (p === "/api/hosts/rename") {
        const alias = String(body.name || "").trim().slice(0, 80);
        if (!body.id) return json({ error: "id required" }, 400);
        await db.prepare("UPDATE hosts SET alias = ? WHERE id = ?").bind(alias || null, String(body.id)).run();
        return json({ ok: true });
      }
      // Publish / read the current update release (admin). The manifest is signed
      // offline with the Ed25519 key; this just records what hosts should fetch.
      if (p === "/api/release" && req.method === "GET") {
        const r = await db.prepare("SELECT version, bin_url, updated FROM release WHERE id = 1").first();
        return json({ release: r || null });
      }
      if (p === "/api/release" && req.method === "POST") {
        const version = String(body.version || "").trim().slice(0, 32);
        const sha256 = String(body.sha256 || "").trim().toLowerCase();
        const sig = String(body.sig || "").trim().slice(0, 512);
        const bin_url = String(body.bin_url || "").trim().slice(0, 2048);
        if (!/^\d{1,4}(\.\d{1,4}){1,3}$/.test(version)) return json({ error: "version must look like 0.3.5" }, 400);
        if (!/^[0-9a-f]{64}$/.test(sha256)) return json({ error: "sha256 must be 64 hex chars" }, 400);
        if (!sig) return json({ error: "sig required" }, 400);
        if (!/^https:\/\//.test(bin_url)) return json({ error: "bin_url must be an https URL" }, 400);
        await db.prepare(
          "INSERT INTO release (id, version, sha256, sig, bin_url, updated) VALUES (1, ?1, ?2, ?3, ?4, ?5) " +
          "ON CONFLICT(id) DO UPDATE SET version = ?1, sha256 = ?2, sig = ?3, bin_url = ?4, updated = ?5"
        ).bind(version, sha256, sig, bin_url, Date.now()).run();
        return json({ ok: true, version });
      }
      if (p === "/api/client/connect") {
        const h = await db.prepare("SELECT last_seen FROM hosts WHERE id = ?").bind(String(body.host || "")).first();
        const age = h ? Date.now() - h.last_seen : null;
        if (age === null || age >= ONLINE_MS) return json({ error: "offline", age }, 409);
        const sid = crypto.randomUUID();
        await put(db, "host:" + body.host, { t: "connect", sid, opts: body.opts || {} });
        return json({ sid, sidTok: await sidToken(env, sid) });
      }
      if (p === "/api/client/send") {
        if (!safeEqual(String(body.sidTok || ""), await sidToken(env, String(body.sid || "")))) return json({ error: "bad session" }, 403);
        await put(db, "host:" + body.host, { t: body.bye ? "bye" : "signal", sid: body.sid, data: body.data });
        return json({ ok: true });
      }
      if (p === "/api/client/poll") {
        if (!safeEqual(String(body.sidTok || ""), await sidToken(env, String(body.sid || "")))) return json({ error: "bad session" }, 403);
        return json({ msgs: await take(db, "client:" + body.sid, 8000, 800) }); // same CPU budget as the host poll
      }
      if (p === "/api/hosts/forget") {
        await db.prepare("DELETE FROM hosts WHERE id = ?").bind(body.id).run();
        return json({ ok: true });
      }
      // Self-configuring installer download. Bakes the settings (this Worker's
      // URL, the shared HOST_KEY, the PC name, and the update key) into a
      // trailer appended to the base exe, so a parent downloads one file and
      // double-clicks it with nothing to type. HOST_KEY never reaches the
      // page; it is embedded here, server-side, and the download is behind the
      // admin login (isClient).
      if (p === "/api/installer" && req.method === "GET") {
        const up = await fetch(RELEASE + "/neiner-remote.exe", { redirect: "follow" });
        if (!up.ok || !up.body) return new Response("Couldn't get the installer from GitHub (" + up.status + "). Try again in a minute.", { status: 502 });
        const name = (url.searchParams.get("name") || "My PC").trim().slice(0, 60) || "My PC";
        const cfg = {
          server: url.origin,
          key: env.HOST_KEY,
          name,
          helper: env.HELPER || "",
          update_pubkey: env.UPDATE_PUBKEY || UPDATE_PUBKEY,
        };
        const cfgBytes = new TextEncoder().encode(JSON.stringify(cfg));
        const MAGIC = new Uint8Array([0x4e, 0x52, 0x43, 0x46, 0x47, 0x31, 0x0a, 0x00]); // "NRCFG1\n\0"
        const foot = new Uint8Array(12);
        new DataView(foot.buffer).setUint32(0, cfgBytes.length, false); // length, big-endian
        foot.set(MAGIC, 4);
        const tail = new Uint8Array(cfgBytes.length + 12);
        tail.set(cfgBytes, 0);
        tail.set(foot, cfgBytes.length);
        // Stream the exe through and add the settings at the end: buffering 12 MB here
        // would cost more CPU than the free plan allows.
        const { readable, writable } = new TransformStream();
        ctx.waitUntil((async () => {
          await up.body.pipeTo(writable, { preventClose: true });
          const w = writable.getWriter();
          await w.write(tail);
          await w.close();
        })().catch(() => {}));
        const slug = name.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "") || "pc";
        return new Response(readable, {
          headers: {
            "content-type": "application/octet-stream",
            "content-disposition": `attachment; filename="neiner-remote-${slug}.exe"`,
            "cache-control": "no-store",
          },
        });
      }
    }

    if (isHost) {
      if (p === "/api/host/poll") {
        if (!body.id) return json({ error: "id required" }, 400);
        const hid = String(body.id).slice(0, 128);
        const hinfo = JSON.stringify(body.info || {}).slice(0, 8192); // cap stored info against bloat
        // Only write when something changed or the heartbeat is getting old (saves D1 free-tier writes).
        await db
          .prepare(
            "INSERT INTO hosts (id, name, info, last_seen, ip) VALUES (?1, ?2, ?3, ?4, ?5) ON CONFLICT(id) DO UPDATE SET name = ?2, info = ?3, last_seen = ?4, ip = ?5 " +
              "WHERE hosts.last_seen < ?4 - 20000 OR hosts.info IS NOT ?3 OR hosts.name IS NOT ?2"
          )
          .bind(hid, String(body.name || hid).slice(0, 80), hinfo, Date.now(), req.headers.get("cf-connecting-ip") || "")
          .run();
        if (Math.random() < 0.1) {
          await db.prepare("DELETE FROM msgs WHERE created < ?").bind(Date.now() - 2 * 60000).run();
          await db.prepare("DELETE FROM authfail WHERE until < ?").bind(Date.now() - 3600000).run();
        }
        // Hand queued tile commands to the PC (expire ones nobody picked up in 10 min).
        if (Math.random() < 0.1) await db.prepare("UPDATE cmds SET status = 'expired', done = ?2 WHERE status = 'queued' AND created < ?1").bind(Date.now() - 600000, Date.now()).run();
        const { results: cq } = await db.prepare("SELECT id, cmd, arg FROM cmds WHERE host = ? AND status = 'queued' AND created > ? ORDER BY id LIMIT 5").bind(hid, Date.now() - 600000).all();
        if (cq.length) await db.prepare(`UPDATE cmds SET status = 'sent' WHERE id IN (${cq.map(() => "?").join(",")})`).bind(...cq.map((c) => c.id)).run();
        if (Math.random() < 0.05) await db.prepare("DELETE FROM cmds WHERE created < ?").bind(Date.now() - 7 * 86400000).run();
        return json({ msgs: await take(db, "host:" + hid, 12000, 2000), cmds: cq }); // 2 s, not faster: each check costs CPU and the free plan kills a request at 10 ms
      }
      if (p === "/api/host/cmdresult") {
        const out = String(body.out ?? "").slice(0, 60000);
        await db.prepare("UPDATE cmds SET status = ?1, result = ?2, done = ?3 WHERE id = ?4 AND host = ?5")
          .bind(body.ok ? "done" : "failed", out, Date.now(), Number(body.cmdId), String(body.id)).run();
        return json({ ok: true });
      }
      if (p === "/api/host/send") {
        await put(db, "client:" + body.sid, { t: "signal", data: body.data });
        return json({ ok: true });
      }
      // Signed self-update. The signed manifest lives in D1 (published from the
      // dashboard); the binary lives wherever bin_url points, typically Google
      // Drive, which this Worker proxies. The agent verifies the Ed25519
      // signature and the SHA-256 before installing, so the store is untrusted:
      // a tampered binary or a swapped URL is caught by the hash check. Falls
      // back to the AGENT R2 bucket if no D1 release is published.
      if (p === "/api/agent/manifest") {
        // Only self-healing agents (0.3.11+) may update: older updaters can strand a
        // PC offline. 0.3.13+ say their version; for older ones, judge by network:
        // offer only if every PC recently seen from this IP is already 0.3.11+.
        const SAFE = [0, 3, 11];
        const vge = (v) => { const a = String(v || "0").split(".").map(Number); for (let i = 0; i < 3; i++) { if ((a[i] || 0) !== SAFE[i]) return (a[i] || 0) > SAFE[i]; } return true; };
        const av = req.headers.get("x-agent-version");
        let allowed = av ? vge(av) : false;
        if (!av) {
          const cip = req.headers.get("cf-connecting-ip") || "";
          const { results: same } = await db.prepare("SELECT info FROM hosts WHERE ip = ? AND last_seen > ?").bind(cip, Date.now() - 10 * 60000).all();
          allowed = same.length > 0 && same.every((h) => { try { return vge(JSON.parse(h.info || "{}").version); } catch { return false; } });
        }
        if (!allowed) return json({ error: "no release for this agent" }, 404);
        const r = await db.prepare("SELECT version, sha256, sig, manifest_url FROM release WHERE id = 1").first();
        if (r && r.manifest_url) {
          const up = await fetch(r.manifest_url, { redirect: "follow", cf: { cacheTtl: 0 } });
          if (up.ok) return new Response(up.body, { headers: { "content-type": "application/json", "cache-control": "no-store" } });
          return json({ error: "manifest upstream " + up.status }, 502);
        }
        if (r && r.version) return json({ version: r.version, sha256: r.sha256, sig: r.sig });
        if (env.AGENT) { const o = await env.AGENT.get("manifest.json"); if (o) return new Response(o.body, { headers: { "content-type": "application/json", "cache-control": "no-store" } }); }
        return json({ error: "no release" }, 404);
      }
      if (p === "/api/agent/bin") {
        const r = await db.prepare("SELECT bin_url FROM release WHERE id = 1").first();
        if (r && r.bin_url) {
          const up = await fetch(r.bin_url, { redirect: "follow", cf: { cacheTtl: 0 } });
          if (!up.ok) return new Response("upstream " + up.status, { status: 502 });
          return new Response(up.body, { headers: { "content-type": "application/octet-stream", "cache-control": "no-store" } });
        }
        if (env.AGENT) { const o = await env.AGENT.get("neiner-remote.exe"); if (o) return new Response(o.body, { headers: { "content-type": "application/octet-stream", "cache-control": "no-store" } }); }
        return new Response("no binary", { status: 404 });
      }
    }
    return json({ error: "not found" }, 404);
  },
};
