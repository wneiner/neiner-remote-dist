// neiner//remote server: the dashboard page, sign-in, and the go-between that introduces a browser
// to a PC. Pushed to main, GitHub Actions deploys it; don't edit it in the Cloudflare dashboard.
// Bindings (Settings -> Variables and Secrets / Bindings):
//   DB              D1 database binding (required)
//   HUB             Durable Object namespace for the class Hub below: one open line per PC
//   ADMIN_PASSWORD  secret: password for the browser console (required)
//   HOST_KEY        secret: the key PCs from before 0.3.15 share; newer ones have their own (required)
//   TURN_KEY_ID     optional: Cloudflare Realtime TURN key id
//   TURN_KEY_TOKEN  optional secret: Cloudflare Realtime TURN API token
//   AGENT           optional: R2 bucket used for updates only if no release is set
//   UPDATE_PUBKEY   optional: overrides the built-in update public key in installers
//   HELPER          optional: name shown on the host's screen as who can help (e.g. "Wade")
// A message goes straight down the PC's line, or waits in a D1 mailbox when there is none.
// Media never touches the Worker: it flows browser <-> host over WebRTC (DTLS-SRTP).

const CLIENT_HTML = __CLIENT_HTML__;

const RELEASE = "https://github.com/wneiner/neiner-remote-dist/releases/latest/download";
// Public half of the update signing key: PCs only install updates signed with the private half.
const UPDATE_PUBKEY = "YlZaMzbL2k7C7Gu9o4ZFKESxXKeaHJejZQG10E8SKQU=";
const enc = new TextEncoder();
const json = (v, status = 200) =>
  new Response(JSON.stringify(v), { status, headers: { "content-type": "application/json", "cache-control": "no-store" } });
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const ONLINE_MS = 45000; // for PCs that check in (every ~12 s). A PC with an open line is online as long as the line is.
// One PC with a damaged status must never take the whole list down.
const parseInfo = (t) => { try { const v = JSON.parse(t || "{}"); return v && typeof v === "object" && !Array.isArray(v) ? v : {}; } catch { return {}; } };

let schemaReady = false;
async function ensureSchema(db) {
  if (schemaReady) return;
  // Fresh isolate: one cheap probe of the newest columns instead of re-running all
  // the DDL, which alone could blow the free plan's 10 ms CPU limit.
  try {
    await db.prepare("SELECT (SELECT ip FROM hosts LIMIT 1), (SELECT alias FROM hosts LIMIT 1), (SELECT manifest_url FROM release LIMIT 1), (SELECT id FROM cmds LIMIT 1), (SELECT id FROM chat LIMIT 1), (SELECT id FROM msgs LIMIT 1), (SELECT n FROM authfail LIMIT 1), (SELECT v FROM settings LIMIT 1), (SELECT gen FROM pckeys LIMIT 1), (SELECT code FROM enroll LIMIT 1)").first();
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
    // Every PC has its own key (see pcKey). Removing a PC deletes its row, which ends the key.
    db.prepare("CREATE TABLE IF NOT EXISTS pckeys (id TEXT PRIMARY KEY, gen INTEGER NOT NULL)"),
    // Setup codes: what a downloaded installer trades for its PC's key. Only a hash is kept.
    db.prepare("CREATE TABLE IF NOT EXISTS enroll (code TEXT PRIMARY KEY, name TEXT, pc TEXT, exp INTEGER NOT NULL)"),
    // settings: totp / totp_pending (sign-in codes, off until set up), pcsecret, sharedoff.
    db.prepare("CREATE TABLE IF NOT EXISTS settings (k TEXT PRIMARY KEY, v TEXT NOT NULL)"),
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
// Counts a try before it is checked, in one step, so guesses sent all at once can't slip past the
// limit together. False: too many, wait. `free` tries cost nothing; after that each one locks for
// a while, up to five minutes. The right answer clears the count.
async function mayTry(db, key, free) {
  const now = Date.now();
  return !!(await db.prepare(
    "INSERT INTO authfail (ip, n, until) VALUES (?1, 1, ?2 - 5000) ON CONFLICT(ip) DO UPDATE SET n = n + 1, " +
    "until = CASE WHEN n + 1 >= ?3 THEN ?2 + MIN((n + 3 - ?3) * (n + 3 - ?3) * 1000, 300000) ELSE ?2 - 5000 END WHERE until <= ?2 RETURNING n").bind(key, now, free).first());
}
const triesOver = (db, ...keys) => db.batch(keys.map((k) => db.prepare("DELETE FROM authfail WHERE ip = ?").bind(k)));
async function clientOK(req, env) {
  const t = (req.headers.get("authorization") || "").replace(/^Bearer /, "");
  const parts = t.split(".");
  if (parts.length !== 2) return false; // reject malformed / extra-segment tokens
  const [exp, sig] = parts;
  if (!/^\d{1,15}$/.test(exp) || !sig || +exp < Date.now()) return false; // numeric, in-range, unexpired
  return safeEqual(sig, await hmac(sessionSecret(env), "client|" + exp));
}
const codeHash = (env, code) => hmac(sessionSecret(env), "enroll|" + code);
// A session capability bound to one sid: the client must present it to poll/send on that session,
// so a valid console token alone cannot read or inject into a session it did not create.
const sidToken = (env, sid) => hmac(sessionSecret(env), "sid|" + sid);
// ---------------------------------------------------------------- PC keys
// Each PC signs in with its own key, pc1.<id>.<gen>.<signature>. It only works for that PC, and
// removing the PC ends it. The first version used one key shared by every PC (HOST_KEY); PCs
// that still have it trade it in by themselves, and it can be retired once none use it.
let pcSecret = null, sharedOff = { at: 0, v: false };
async function getPcSecret(db) {
  if (pcSecret) return pcSecret;
  await db.prepare("INSERT OR IGNORE INTO settings (k, v) VALUES ('pcsecret', ?)").bind(JSON.stringify({ s: randB32(48) })).run();
  return (pcSecret = JSON.parse((await db.prepare("SELECT v FROM settings WHERE k = 'pcsecret'").first()).v).s);
}
const validId = (id) => typeof id === "string" && /^[A-Za-z0-9_-]{1,128}$/.test(id);
async function issuePcKey(db, id) {
  const { gen } = await db.prepare("INSERT INTO pckeys (id, gen) VALUES (?1, ?2) ON CONFLICT(id) DO UPDATE SET gen = MAX(gen + 1, ?2) RETURNING gen").bind(id, Date.now()).first();
  genCache.delete(id);
  return "pc1." + id + "." + gen + "." + (await hmac(await getPcSecret(db), "pc|" + id + "|" + gen));
}
const genCache = new Map(); // id -> { gen, at }, so a busy PC doesn't cost a lookup per request
// Who is calling: { id } for a PC's own key, { id: null } for the shared key, or null. fresh skips
// what this server copy remembers: a line stays open for days, so its key is always looked up.
async function hostAuth(req, env, db, fresh) {
  const t = (req.headers.get("authorization") || "").replace(/^Bearer /, "");
  if (!t.startsWith("pc1.")) {
    if (!env.HOST_KEY || !safeEqual(t, env.HOST_KEY)) return null;
    if (fresh || Date.now() - sharedOff.at > 60000) sharedOff = { at: Date.now(), v: !!(await setting(db, "sharedoff")) };
    return sharedOff.v ? null : { id: null };
  }
  const [, id, gen, sig, more] = t.split(".");
  if (more || !validId(id) || !/^\d{1,15}$/.test(gen || "") || !safeEqual(sig, await hmac(await getPcSecret(db), "pc|" + id + "|" + gen))) return null;
  let c = genCache.get(id);
  if (fresh || !c || Date.now() - c.at > 60000) {
    const r = await db.prepare("SELECT gen FROM pckeys WHERE id = ?").bind(id).first();
    genCache.set(id, (c = { gen: r ? r.gen : -1, at: Date.now() }));
  }
  return c.gen === +gen ? { id } : null;
}
// Session ids are tied to the PC they were made for, so one PC can't answer for another.
const newSid = async (env, host) => { const u = crypto.randomUUID(); return u + "-" + (await hmac(sessionSecret(env), "for|" + u + "|" + host)).slice(0, 20); };
const sidFor = async (env, sid, host) => { const u = String(sid || "").slice(0, 36); return safeEqual(String(sid).slice(37), (await hmac(sessionSecret(env), "for|" + u + "|" + host)).slice(0, 20)); };

// ---------------------------------------------------------------- the line to each PC
// Every PC keeps one WebSocket open to this object. It sleeps while nothing happens, so an idle
// PC costs next to nothing, and a request reaches the PC in milliseconds instead of waiting for
// its next check-in. D1 stays the record of everything, and plain check-ins still work whenever
// a WebSocket can't get through.
export class Hub {
  constructor(state, env) {
    this.state = state; this.env = env;
    state.setWebSocketAutoResponse(new WebSocketRequestResponsePair("ping", "pong")); // answered while asleep
  }
  async fetch(req) {
    const url = new URL(req.url);
    if (url.pathname === "/push") {
      const { id, msg } = await req.json();
      let ok = false;
      const text = JSON.stringify(msg);
      for (const ws of this.live(id)) try { ws.send(text); ok = true; } catch { /* closing */ }
      return json({ ok });
    }
    if (url.pathname === "/online") {
      return json({ ids: [...new Set(this.state.getWebSockets().filter((w) => this.fresh(w)).map((w) => this.state.getTags(w)[0]))] });
    }
    if (url.pathname === "/drop") { for (const ws of this.state.getWebSockets(url.searchParams.get("id"))) ws.close(4001, "removed"); return json({ ok: true }); }
    const id = req.headers.get("x-pc-id");
    const [client, server] = Object.values(new WebSocketPair());
    for (const old of this.state.getWebSockets(id)) try { old.close(4000, "replaced"); } catch { /* gone */ }
    this.state.acceptWebSocket(server, [id]);
    server.serializeAttachment({ id, ip: req.headers.get("cf-connecting-ip") || "", at: Date.now(), own: !!req.headers.get("x-pc-own") });
    return new Response(null, { status: 101, webSocket: client });
  }
  // The PC pings every 20 s; a line that went quiet is dead even if nobody has said so yet.
  fresh(ws) {
    const t = this.state.getWebSocketAutoResponseTimestamp(ws);
    return Date.now() - Math.max(t ? t.getTime() : 0, ws.deserializeAttachment()?.at || 0) < 50000;
  }
  live(id) { return this.state.getWebSockets(id).filter((w) => this.fresh(w)); }
  async webSocketMessage(ws, data) {
    let m; try { m = JSON.parse(data); } catch { return; }
    const { id, ip, own } = ws.deserializeAttachment();
    if (m?.t !== "hb") return;
    try { // a hiccup in the database must not cost the PC its line; the next heartbeat makes up for it
      await saveHost(this.env.DB, id, m.name, m.info, ip, own).run();
      for (let more = m.first ? 6 : 0; more > 0; more--) { // just connected: hand over whatever was waiting
        const { msgs, cmds } = await waiting(this.env.DB, id);
        if (msgs.length || cmds.length) ws.send(JSON.stringify({ msgs, cmds }));
        if (cmds.length < 5 && msgs.length < 50) break;
      }
    } catch (e) { console.error("heartbeat", id, e?.stack || e); }
  }
  async webSocketClose(ws, code) {
    const { id } = ws.deserializeAttachment();
    if (code === 4000 || this.live(id).some((w) => w !== ws)) return;
    // Give it 15 s to come back before the dashboard calls it offline.
    await this.env.DB.prepare("UPDATE hosts SET last_seen = MIN(last_seen, ?2) WHERE id = ?1").bind(id, Date.now() - ONLINE_MS + 15000).run();
  }
  webSocketError() { /* close follows */ }
}
const hubCall = async (env, path, body) => {
  const r = await env.HUB.get(env.HUB.idFromName("hub")).fetch("https://hub" + path, body ? { method: "POST", body: JSON.stringify(body) } : undefined);
  return r.json();
};
// Sends straight down the PC's line. False means use the mailbox.
async function push(env, id, msg) {
  if (!env.HUB) return false;
  try { return (await hubCall(env, "/push", { id, msg })).ok; } catch { return false; }
}
async function toHost(env, id, msg) {
  if (!(await push(env, id, { msgs: [{ ...msg, age: 0 }], cmds: [] }))) await put(env.DB, "host:" + id, msg);
}
// What a PC says about itself, as stored: always whole, valid JSON. Long text is cut inside its field.
function packInfo(info) {
  if (!info || typeof info !== "object" || Array.isArray(info)) return "{}";
  const s = JSON.stringify(info);
  if (s.length <= 8192) return s;
  const cut = JSON.stringify(info, (k, v) => typeof v === "string" ? v.slice(0, 200) : Array.isArray(v) ? v.slice(0, 16) : v);
  return cut.length <= 8192 ? cut : JSON.stringify({ version: String(info.version || "").slice(0, 20), own: info.own === true });
}
// own: the PC used its own key. If that key's row is gone the PC was removed, and stays removed.
const saveHost = (db, id, name, info, ip, own) => db
  .prepare("INSERT INTO hosts (id, name, info, last_seen, ip) SELECT ?1, ?2, ?3, ?4, ?5 WHERE ?6 = 0 OR EXISTS (SELECT 1 FROM pckeys WHERE id = ?1) ON CONFLICT(id) DO UPDATE SET name = ?2, info = ?3, last_seen = ?4, ip = ?5 " +
    "WHERE hosts.last_seen < ?4 - 20000 OR hosts.info IS NOT ?3 OR hosts.name IS NOT ?2")
  .bind(id, (typeof name === "string" && name.trim() || id).slice(0, 80), packInfo(info), Date.now(), ip || "", own ? 1 : 0);
// Commands wait up to ten minutes for a PC to come back, but restarting, shutting down or signing
// someone out only makes sense right now, not when the PC happens to turn up later.
const CMDS = "UPDATE cmds SET status = 'sent' WHERE id IN (SELECT id FROM cmds WHERE host = ?1 AND status = 'queued' AND created > ?2 - CASE WHEN cmd IN ('reboot', 'shutdown', 'logoff', 'lock', 'kill') THEN 60000 ELSE 600000 END ORDER BY id LIMIT 5) RETURNING id, cmd, arg";
async function waiting(db, id) {
  const [mail, cmds] = await db.batch([db.prepare(CLAIM).bind("host:" + id), db.prepare(CMDS).bind(id, Date.now())]);
  return { msgs: claimed(mail.results), cmds: cmds.results };
}
// Who is on right now: PCs with an open line, plus those that checked in lately.
async function markOnline(env, rows) {
  if (!env.HUB) return rows;
  try { const now = Date.now(), ids = new Set((await hubCall(env, "/online")).ids); for (const h of rows) if (ids.has(h.id)) h.last_seen = Math.max(h.last_seen, now); } catch { /* check-in times still tell */ }
  return rows;
}

// ---------------------------------------------------------------- authenticator codes (TOTP)
// Locked out with no phone and no recovery codes? In the Cloudflare dashboard, open the D1
// database's console and run: DELETE FROM settings WHERE k = 'totp'
const B32 = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
const randB32 = (n) => [...crypto.getRandomValues(new Uint8Array(n))].map((b) => B32[b & 31]).join("");
function b32bytes(t) {
  const out = []; let v = 0, bits = 0;
  for (const c of t) { v = (v << 5) | B32.indexOf(c); bits += 5; if (bits >= 8) { bits -= 8; out.push((v >> bits) & 255); v &= (1 << bits) - 1; } }
  return new Uint8Array(out);
}
// Returns the matching 30 s step (one step of clock drift allowed each way), or 0.
async function totpStep(secret, code) {
  const key = await crypto.subtle.importKey("raw", b32bytes(secret), { name: "HMAC", hash: "SHA-1" }, false, ["sign"]);
  const step = Math.floor(Date.now() / 30000);
  for (const st of [step, step - 1, step + 1]) {
    const m = new DataView(new ArrayBuffer(8)); m.setUint32(4, st);
    const h = new DataView(await crypto.subtle.sign("HMAC", key, m.buffer)), o = h.getUint8(19) & 15;
    if (safeEqual(String((h.getUint32(o) & 0x7fffffff) % 1e6).padStart(6, "0"), code)) return st;
  }
  return 0;
}
async function setting(db, k) { const r = await db.prepare("SELECT v FROM settings WHERE k = ?").bind(k).first(); return r ? { ...JSON.parse(r.v), raw: r.v } : null; }
const putSetting = (db, k, v) => db.prepare("INSERT INTO settings (k, v) VALUES (?1, ?2) ON CONFLICT(k) DO UPDATE SET v = ?2").bind(k, JSON.stringify(v)).run();
// Checks an app code or a recovery code and uses it up, so neither works twice.
async function useCode(db, env, t, input) {
  const code = String(input || "").toUpperCase().replace(/[^A-Z0-9]/g, "");
  const next = { secret: t.secret, codes: t.codes, last: t.last || 0 };
  if (/^\d{6}$/.test(code)) {
    const st = await totpStep(t.secret, code);
    if (!st || st <= next.last) return false;
    next.last = st;
  } else if (code.length === 10) {
    const h = await hmac(sessionSecret(env), "rec|" + code);
    if (!next.codes.includes(h)) return false;
    next.codes = next.codes.filter((c) => c !== h);
  } else return false;
  const r = await db.prepare("UPDATE settings SET v = ?1 WHERE k = 'totp' AND v = ?2").bind(JSON.stringify(next), t.raw).run();
  return r.meta.changes === 1; // someone else used a code in the same instant: refuse this one
}
// A device that passed the code step once skips it for 90 days. Tied to the secret, so
// turning the step off or setting it up again forgets every device.
const deviceSig = (env, t, exp) => hmac(sessionSecret(env), "dev|" + t.secret + "|" + exp);
async function deviceOK(env, t, tok) {
  const [exp, sig, more] = String(tok || "").split(".");
  return /^\d{1,15}$/.test(exp) && !more && +exp > Date.now() && safeEqual(sig, await deviceSig(env, t, exp));
}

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
const CLAIM = "DELETE FROM msgs WHERE id IN (SELECT id FROM msgs WHERE box = ?1 ORDER BY id LIMIT 50) RETURNING id, body, created";
const claimed = (rows) => rows.sort((a, b) => a.id - b.id).map((r) => ({ ...JSON.parse(r.body), age: Date.now() - r.created }));
async function take(db, box, wait, every) {
  const end = Date.now() + wait;
  const maxLoops = Math.min(40, Math.ceil(wait / every));
  for (let i = 0; i < maxLoops; i++) {
    const peek = await db.prepare("SELECT 1 FROM msgs WHERE box = ? LIMIT 1").bind(box).first();
    if (peek) {
      const { results } = await db
        .prepare(CLAIM)
        .bind(box)
        .all();
      if (results.length) return claimed(results);
    }
    if (Date.now() + every > end) break;
    await sleep(every);
  }
  return [];
}

// PCs that can wake h: on now, new enough to know how, and behind the same internet connection
// (same address, or the same /64 for IPv6).
const net64 = (ip) => ip.includes(":") ? ip.replace(/::.*/, "").split(":").slice(0, 4).join(":") : ip;
const wakers = (all, h, now) => !h.info.mac || !h.ip ? [] : all.filter((x) => x.id !== h.id && now - x.last_seen < ONLINE_MS && x.info.mac && x.ip && net64(x.ip) === net64(h.ip));

const housekeeping = (db, now = Date.now()) => db.batch([
  db.prepare("DELETE FROM msgs WHERE created < ?").bind(now - 2 * 60000),
  db.prepare("DELETE FROM authfail WHERE until < ?").bind(now - 3600000),
  db.prepare("UPDATE cmds SET status = 'expired', done = ?2 WHERE status IN ('queued', 'sent') AND created < ?1").bind(now - 600000, now),
  db.prepare("DELETE FROM cmds WHERE created < ?1 OR (cmd = 'peek' AND created < ?2)").bind(now - 7 * 86400000, now - 300000),
]);

// Queues a tile command and nudges the PC's open check-in, so it runs in about 2 s instead of
// waiting for the next one. Agents ignore a message without a session id, old ones included.
// Returns 0 for a PC that isn't in the list (any more).
async function queueCmd(env, host, cmd, arg) {
  const db = env.DB, r = await db.prepare("INSERT INTO cmds (host, cmd, arg, status, created) SELECT ?1, ?2, ?3, 'queued', ?4 WHERE EXISTS (SELECT 1 FROM hosts WHERE id = ?1) RETURNING id").bind(host, cmd, arg, Date.now()).first();
  if (!r) return 0;
  if (await push(env, host, { msgs: [], cmds: [{ id: r.id, cmd, arg }] })) await db.prepare("UPDATE cmds SET status = 'sent' WHERE id = ? AND status = 'queued'").bind(r.id).run();
  else await put(db, "host:" + host, { t: "wake" });
  return r.id;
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
        method: "POST", signal: AbortSignal.timeout(4000),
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
// Reads a request body, but never more than max bytes of it, whoever sends it.
async function readBody(req, max) {
  if (+req.headers.get("content-length") > max) return null;
  if (!req.body) return "";
  const parts = []; let n = 0;
  for (const rd = req.body.getReader(); ;) {
    const { done, value } = await rd.read();
    if (done) break;
    if ((n += value.length) > max) { rd.cancel().catch(() => {}); return null; }
    parts.push(value);
  }
  return new TextDecoder().decode(parts.length === 1 ? parts[0] : await new Blob(parts).arrayBuffer());
}
// Only the page's own script may run. It carries a token made fresh for every load, which the page's
// security policy names. (Not a fingerprint: Cloudflare may add scripts of its own to the page.)
const cut = CLIENT_HTML.lastIndexOf("<script>"), PAGE = [CLIENT_HTML.slice(0, Math.max(cut, 0)), CLIENT_HTML.slice(cut < 0 ? 0 : cut + 8)];
export default {
  async fetch(req, env, ctx) {
    try { return await route(req, env, ctx); } catch (e) {
      console.error(req.method, new URL(req.url).pathname, e?.stack || e);
      return json({ error: "The server had a hiccup. Try again in a moment." }, 500);
    }
  },
};
async function route(req, env, ctx) {
    const url = new URL(req.url);
    const p = url.pathname;
    if ((req.method === "GET" || req.method === "HEAD") && (p === "/" || p === "/index.html")) {
      const nonce = crypto.randomUUID();
      return new Response(req.method === "HEAD" ? null : PAGE[0] + `<script nonce="${nonce}">` + PAGE[1], {
        headers: {
          "content-type": "text/html; charset=utf-8",
          "cache-control": "no-store",
          "x-frame-options": "SAMEORIGIN",
          "x-content-type-options": "nosniff",
          "strict-transport-security": "max-age=31536000",
          "permissions-policy": "camera=(), geolocation=(), payment=(), usb=()",
          "referrer-policy": "no-referrer",
          // The page is one inline script and inline styles; it talks only to this origin
          // (WebRTC isn't covered by connect-src). Only this page may frame itself (two PCs side by side).
          "content-security-policy":
            "default-src 'none'; script-src 'nonce-" + nonce + "'; style-src 'unsafe-inline'; " +
            "img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self'; " +
            "font-src 'self'; form-action 'none'; frame-src 'self'; frame-ancestors 'self'; base-uri 'none'",
        },
      });
    }
    if (!p.startsWith("/api/")) return new Response("not found", { status: 404 });
    if (!env.DB) return json({ error: "D1 binding DB is missing" }, 500);
    if (!env.ADMIN_PASSWORD || !env.HOST_KEY) return json({ error: "ADMIN_PASSWORD and HOST_KEY must be set" }, 500);
    await ensureSchema(env.DB);
    const db = env.DB;
    const raw = req.method === "POST" ? await readBody(req, p === "/api/host/cmdresult" ? 400000 : 65536) : "";
    if (raw === null) return json({ error: "request too large" }, 413);
    let body = {};
    try { body = JSON.parse(raw || "{}"); } catch { /* treated as empty */ }
    if (!body || typeof body !== "object") body = {};

    // ---- browser
    if (p === "/api/login" && req.method === "POST") {
      // 5 free tries so a typo never locks the owner out; a strong password remains the real gate.
      const ip = req.headers.get("cf-connecting-ip") || "?";
      if (!(await mayTry(db, ip, 5))) { await sleep(1200); return json({ error: "Too many tries. Wait a few minutes." }, 429); }
      if (!safeEqual(await hmac("pw", String(body.password || "")), await hmac("pw", env.ADMIN_PASSWORD))) {
        await sleep(1200);
        return json({ error: "wrong password" }, 401);
      }
      const totp = await setting(db, "totp");
      let device;
      if (totp && !(await deviceOK(env, totp, body.device))) {
        if (!body.code) return json({ need: "code" });
        // Wrong codes also count across all addresses: only six digits stand between
        // someone who already has the password and these PCs.
        if (!(await mayTry(db, "code", 10))) return json({ error: "Too many wrong codes. Wait a few minutes.", need: "code" }, 429);
        if (!(await useCode(db, env, totp, body.code))) {
          await sleep(1200);
          return json({ error: "wrong code", need: "code" }, 401);
        }
        await triesOver(db, "code");
        if (body.trust) { const exp = Date.now() + 90 * 864e5; device = exp + "." + (await deviceSig(env, totp, exp)); }
      }
      await triesOver(db, ip);
      return json({ token: await makeToken(env), device });
    }
    // A new PC trades the setup code from its installer's file name for its own key.
    if (p === "/api/enroll" && req.method === "POST") {
      const ip = "enroll " + (req.headers.get("cf-connecting-ip") || "?"), now = Date.now();
      const row = await db.prepare("SELECT n, until FROM authfail WHERE ip = ?").bind(ip).first();
      if (row && row.n >= 10 && row.until > now - 600000) return json({ error: "Too many tries. Wait ten minutes." }, 429);
      const code = String(body.code || "").toUpperCase().replace(/[^A-Z2-7]/g, "");
      // The same PC may use its code again (setup was interrupted); another PC may not.
      const hit = code.length === 12 && validId(body.id) && (await db.prepare("UPDATE enroll SET pc = ?2 WHERE code = ?1 AND exp > ?3 AND (pc IS NULL OR pc = ?2) RETURNING name")
        .bind(await codeHash(env, code), body.id, now).first());
      if (!hit) {
        await db.prepare("INSERT INTO authfail (ip, n, until) VALUES (?1, 1, ?2) ON CONFLICT(ip) DO UPDATE SET n = n + 1, until = ?2").bind(ip, now).run();
        return json({ error: "That setup code isn't valid any more. Download a new installer." }, 403);
      }
      return json({ key: await issuePcKey(db, body.id), name: hit.name, helper: env.HELPER || "" });
    }
    const host = await hostAuth(req, env, db, p === "/api/host/ws");
    const isHost = !!host;
    const isClient = !isHost && (await clientOK(req, env));
    if (!isHost && !isClient) return json({ error: "unauthorized" }, 401);

    if (p === "/api/ice") return json({ iceServers: await iceServers(env) });

    if (isClient) {
      if (p === "/api/hosts") {
        if (Math.random() < 0.05) ctx.waitUntil(housekeeping(db).catch(() => {}));
        const { results } = await db.prepare("SELECT id, name, alias, info, last_seen, ip, (SELECT MAX(c.id) FROM chat c WHERE c.host = hosts.id AND c.who = 'them') AS chat FROM hosts ORDER BY COALESCE(NULLIF(alias,''), name) COLLATE NOCASE").all();
        const now = Date.now();
        for (const h of results) h.info = parseInfo(h.info);
        await markOnline(env, results);
        return json({
          hosts: results.map((h) => {
            const age = Math.max(0, now - h.last_seen);
            return { id: h.id, name: (h.alias && h.alias.trim()) || h.name, realName: h.name, info: h.info, online: age < ONLINE_MS, age, chat: h.chat || 0, wake: age >= ONLINE_MS && wakers(results, h, now).length > 0 };
          }),
        });
      }
      // Tile actions: queue a command for a PC, and read recent results.
      if (p === "/api/hosts/cmd" && req.method === "POST") {
        const allowed = ["peek", "captest", "stats", "lock", "message", "reboot", "shutdown", "logoff", "restart-agent", "check-update", "getlog", "run", "processes", "kill", "services"];
        const cmd = String(body.cmd || "");
        if (!body.id || !allowed.includes(cmd)) return json({ error: "bad command" }, 400);
        const arg = body.arg == null ? null : String(body.arg);
        if (arg && arg.length > 20000) return json({ error: "That's too long: 20,000 characters at most." }, 400); // never run half a command
        const cmdId = await queueCmd(env, String(body.id), cmd, arg);
        return cmdId ? json({ ok: true, cmdId }) : json({ error: "That PC isn't in your list any more." }, 404);
      }
      // Wake a sleeping PC: ask up to two of its neighbors to send the wake-up packet.
      if (p === "/api/hosts/wake") {
        const { results } = await db.prepare("SELECT id, name, alias, info, last_seen, ip FROM hosts").all();
        for (const x of results) x.info = parseInfo(x.info);
        await markOnline(env, results);
        const h = results.find((x) => x.id === String(body.id));
        const by = h ? wakers(results, h, Date.now()).slice(0, 2) : [];
        if (!by.length) return json({ error: "No other PC of yours is on at that place to wake it." }, 409);
        for (const b of by) await queueCmd(env, b.id, "wake", h.info.mac);
        return json({ ok: true, by: by[0].alias || by[0].name });
      }
      // One command's result. A screen picture is deleted as it is handed over: nothing keeps it.
      if (p === "/api/hosts/cmdget") {
        const c = await db.prepare("SELECT cmd, status, result FROM cmds WHERE id = ?").bind(Number(body.cmdId) || 0).first();
        if (!c) return json({ error: "gone" }, 404);
        if (c.cmd === "peek" && c.result) await db.prepare("DELETE FROM cmds WHERE id = ?").bind(Number(body.cmdId) || 0).run();
        return json(c);
      }
      if (p === "/api/hosts/chat") {
        const hid = String(body.id || ""), text = String(body.text || "").trim().slice(0, 1000);
        if (text) {
          const h = await db.prepare("SELECT id, info, last_seen FROM hosts WHERE id = ?").bind(hid).first();
          if (h && Date.now() - h.last_seen >= ONLINE_MS) await markOnline(env, [h]);
          if (!h || Date.now() - h.last_seen >= ONLINE_MS) return json({ error: "That PC is offline, so the message can't get there." }, 409);
          // PCs from before 0.3.15 have no chat window; they show it as a pop-up.
          const v = String(parseInfo(h.info).version || "0").split(".").map(Number);
          const canChat = v[0] > 0 || v[1] > 3 || (v[1] === 3 && v[2] >= 15);
          await db.prepare("INSERT INTO chat (host, who, body, created) VALUES (?, 'me', ?, ?)").bind(hid, text, Date.now()).run();
          await queueCmd(env, hid, canChat ? "chat" : "message", text);
        }
        const { results } = await db.prepare("SELECT id, who, body, created FROM chat WHERE host = ?1 AND id > ?2 ORDER BY id DESC LIMIT 100").bind(hid, Number(body.after) || 0).all();
        return json({ msgs: results.reverse() });
      }
      if (p === "/api/sharedkey") {
        if (body.act === "off") { await putSetting(db, "sharedoff", { at: Date.now() }); sharedOff = { at: 0, v: false }; }
        if (body.act === "on") { await db.prepare("DELETE FROM settings WHERE k = 'sharedoff'").run(); sharedOff = { at: 0, v: false }; }
        const { results } = await db.prepare("SELECT COALESCE(NULLIF(alias,''), name) AS name FROM hosts WHERE CASE WHEN json_valid(info) THEN COALESCE(json_extract(info, '$.own'), 0) ELSE 0 END = 0").all();
        return json({ off: !!(await setting(db, "sharedoff")), left: results.map((r) => r.name) });
      }
      if (p === "/api/2fa") {
        const t = await setting(db, "totp");
        if (body.act === "start" && !t) {
          const secret = randB32(32);
          await putSetting(db, "totp_pending", { secret, at: Date.now() });
          return json({ secret });
        }
        if (body.act === "confirm" && !t) {
          if (!(await mayTry(db, "setup", 20))) return json({ error: "Too many wrong codes. Wait a few minutes." }, 429);
          const pend = await setting(db, "totp_pending");
          if (!pend || Date.now() - pend.at > 30 * 60000) return json({ error: "That setup expired. Start again." }, 400);
          const last = await totpStep(pend.secret, String(body.code || "").replace(/\D/g, ""));
          if (!last) return json({ error: "That code didn't match. Check the app and try the newest code." }, 400);
          const codes = Array.from({ length: 8 }, () => randB32(10));
          const next = { secret: pend.secret, codes: await Promise.all(codes.map((c) => hmac(sessionSecret(env), "rec|" + c))), last };
          await putSetting(db, "totp", next);
          await db.prepare("DELETE FROM settings WHERE k = 'totp_pending'").run();
          await triesOver(db, "setup");
          const exp = Date.now() + 90 * 864e5;
          return json({ on: true, codes, device: exp + "." + (await deviceSig(env, next, exp)) });
        }
        if (body.act === "off" && t) {
          if (!(await mayTry(db, "code", 10))) return json({ error: "Too many wrong codes. Wait a few minutes." }, 429);
          if (!(await useCode(db, env, t, body.code))) return json({ error: "That code didn't match." }, 400);
          await triesOver(db, "code");
          await db.prepare("DELETE FROM settings WHERE k = 'totp'").run();
          return json({ on: false });
        }
        return json({ on: !!t, left: t ? t.codes.length : 0 });
      }
      if (p === "/api/hosts/cmds") {
        const hid = String(url.searchParams.get("id") || body.id || "");
        const { results } = await db.prepare("SELECT id, cmd, arg, status, result, created, done FROM cmds WHERE host = ? AND cmd NOT IN ('peek', 'chat', 'wake') ORDER BY id DESC LIMIT 20").bind(hid).all();
        // The longest command may take 90 s. After three minutes without an answer there won't be one.
        for (const c of results) if (c.status === "sent" && Date.now() - c.created > 180000) c.status = "lost";
        return json({ cmds: results });
      }
      if (p === "/api/hosts/rename") {
        const alias = String(body.name || "").trim().slice(0, 80);
        if (!body.id) return json({ error: "id required" }, 400);
        const r = await db.prepare("UPDATE hosts SET alias = ? WHERE id = ?").bind(alias || null, String(body.id)).run();
        return r.meta.changes ? json({ ok: true }) : json({ error: "That PC isn't in your list any more." }, 404);
      }
      // Publish / read the current update release (admin). The manifest is signed
      // offline with the Ed25519 key; this just records what hosts should fetch.
      if (p === "/api/release" && req.method === "GET") {
        const r = await db.prepare("SELECT version, bin_url, updated, manifest_url FROM release WHERE id = 1").first();
        if (r?.manifest_url) try { // what is really published, not what was written down last time
          const up = await fetch(r.manifest_url, { redirect: "follow", signal: AbortSignal.timeout(4000), cf: { cacheTtl: 300, cacheEverything: true } });
          const v = up.ok && (await up.json()).version;
          if (/^\d{1,4}(\.\d{1,4}){1,3}$/.test(v || "") && v !== r.version) { r.version = v; ctx.waitUntil(db.prepare("UPDATE release SET version = ? WHERE id = 1").bind(v).run().catch(() => {})); }
        } catch { /* GitHub is slow or down: the last known version will do */ }
        return json({ release: r ? { version: r.version, bin_url: r.bin_url, updated: r.updated } : null });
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
        const id = String(body.host || ""), h = await db.prepare("SELECT last_seen FROM hosts WHERE id = ?").bind(id).first();
        const age = h ? Date.now() - h.last_seen : null;
        if (age === null) return json({ error: "offline", age }, 409);
        const sid = await newSid(env, id), msg = { t: "connect", sid, opts: body.opts || {} };
        // An open line answers for itself. The last check-in only counts for a PC without one.
        if (!(await push(env, id, { msgs: [{ ...msg, age: 0 }], cmds: [] }))) {
          if (age >= ONLINE_MS) return json({ error: "offline", age }, 409);
          await put(db, "host:" + id, msg);
        }
        return json({ sid, sidTok: await sidToken(env, sid) });
      }
      if (p === "/api/client/send") {
        if (!safeEqual(String(body.sidTok || ""), await sidToken(env, String(body.sid || "")))) return json({ error: "bad session" }, 403);
        await toHost(env, String(body.host), { t: body.bye ? "bye" : "signal", sid: body.sid, data: body.data });
        return json({ ok: true });
      }
      if (p === "/api/client/poll") {
        if (!safeEqual(String(body.sidTok || ""), await sidToken(env, String(body.sid || "")))) return json({ error: "bad session" }, 403);
        return json({ msgs: await take(db, "client:" + body.sid, 8000, 800) }); // same CPU budget as the host poll
      }
      if (p === "/api/hosts/forget") {
        const id = String(body.id || "");
        await db.batch([db.prepare("DELETE FROM hosts WHERE id = ?").bind(id), db.prepare("DELETE FROM pckeys WHERE id = ?").bind(id), db.prepare("DELETE FROM chat WHERE host = ?").bind(id), db.prepare("DELETE FROM cmds WHERE host = ?").bind(id)]);
        genCache.delete(id);
        if (env.HUB) try { await hubCall(env, "/drop?id=" + encodeURIComponent(id)); } catch { /* its key is gone either way */ }
        return json({ ok: true });
      }
      // Installer download. The file is the same signed-off release for every PC (Windows judges a
      // download by its fingerprint, so a unique file each time would always look suspicious). What
      // makes it this PC's is a one-time setup code in the file name; no key is in the download.
      if (p === "/api/installer" && req.method === "GET") {
        let up; try { up = await fetch(RELEASE + "/neiner-remote.exe", { redirect: "follow" }); } catch { up = { ok: false, status: "no answer" }; }
        if (!up.ok || !up.body) return new Response("Couldn't get the installer from GitHub (" + up.status + "). Try again in a minute.", { status: 502 });
        const name = (url.searchParams.get("name") || "My PC").trim().slice(0, 60) || "My PC", code = randB32(12);
        await db.batch([db.prepare("DELETE FROM enroll WHERE exp < ?").bind(Date.now()),
          db.prepare("INSERT INTO enroll (code, name, exp) VALUES (?, ?, ?)").bind(await codeHash(env, code), name, Date.now() + 7 * 864e5)]);
        const shown = code.match(/.{4}/g).join("-");
        return new Response(up.body, {
          headers: {
            "content-type": "application/octet-stream", "x-setup-code": shown,
            "content-disposition": `attachment; filename="neiner-remote-setup-${shown}.exe"`,
            "cache-control": "no-store",
          },
        });
      }
    }

    if (isHost) {
      // With its own key a PC can only speak for itself.
      if (host.id && ((body.id !== undefined && body.id !== host.id) || (p === "/api/host/send" && !(await sidFor(env, body.sid, host.id))))) return json({ error: "wrong PC" }, 403);
      if (p === "/api/host/ws") {
        const id = host.id || url.searchParams.get("id");
        if (!env.HUB || !validId(id) || (req.headers.get("upgrade") || "").toLowerCase() !== "websocket") return json({ error: "no line here" }, 404);
        const h = new Headers(req.headers); h.set("x-pc-id", id); h.delete("authorization"); h.delete("x-pc-own"); if (host.id) h.set("x-pc-own", "1");
        return env.HUB.get(env.HUB.idFromName("hub")).fetch(new Request("https://hub/line", { headers: h }));
      }
      if (p === "/api/host/rekey") { // trade the shared key for this PC's own
        if (host.id || !validId(body.id)) return json({ error: "nothing to trade" }, 400);
        return json({ key: await issuePcKey(db, body.id) });
      }
      if (p === "/api/host/poll") {
        if (!body.id) return json({ error: "id required" }, 400);
        const hid = String(body.id).slice(0, 128);
        // One round trip for heartbeat, queued commands and the first look in the mailbox:
        // every separate D1 call costs CPU, and the free plan stops a request at 10 ms.
        const now = Date.now(), box = "host:" + hid;
        const [, cmdRows, mail] = await db.batch([saveHost(db, hid, body.name, body.info, req.headers.get("cf-connecting-ip"), !!host.id), db.prepare(CMDS).bind(hid, now), db.prepare(CLAIM).bind(box)]);
        if (Math.random() < 0.05) await housekeeping(db);
        const cq = cmdRows.results;
        if (mail.results.length || cq.length) return json({ msgs: claimed(mail.results), cmds: cq }); // hand it over now, not after the wait
        await sleep(2500);
        return json({ msgs: await take(db, box, 8200, 2500), cmds: cq }); // 2.5 s, not faster: each check costs CPU
      }
      if (p === "/api/host/cmdresult") {
        const out = String(body.out ?? "").slice(0, 60000);
        await db.prepare("UPDATE cmds SET status = ?1, result = ?2, done = ?3 WHERE id = ?4 AND host = ?5")
          .bind(body.ok ? "done" : "failed", out, Date.now(), Number(body.cmdId) || 0, String(body.id)).run();
        return json({ ok: true });
      }
      if (p === "/api/host/chat") { // the person at the PC answered
        const text = String(body.text || "").trim().slice(0, 1000);
        if (!body.id || !text) return json({ error: "id and text required" }, 400);
        await db.prepare("INSERT INTO chat (host, who, body, created) VALUES (?, 'them', ?, ?)").bind(String(body.id).slice(0, 128), text, Date.now()).run();
        return json({ ok: true });
      }
      if (p === "/api/host/send") {
        await put(db, "client:" + body.sid, { t: "signal", data: body.data });
        return json({ ok: true });
      }
      // Signed self-update. The signed manifest lives in D1 (published from the
      // dashboard); the binary lives wherever bin_url points, a GitHub release,
      // which this Worker proxies. The agent verifies the Ed25519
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
          allowed = same.length > 0 && same.every((h) => { try { return vge(parseInfo(h.info).version); } catch { return false; } });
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
}
