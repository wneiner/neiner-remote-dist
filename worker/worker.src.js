// neiner//remote server: the dashboard page, sign-in, and the go-between that introduces a browser
// to a PC. Its source is the Forgejo project neiner-remote; don't edit it in the Cloudflare dashboard.
// Bindings (Settings -> Variables and Secrets / Bindings):
//   DB              D1 database binding (required)
//   HUB             Durable Object namespace for the class Hub below: one open line per PC
//   ADMIN_PASSWORD  secret: password for the browser console (required)
//   HOST_KEY        secret: the key PCs from before 0.3.15 share; newer ones have their own (required)
//   TURN_KEY_ID     optional: Cloudflare Realtime TURN key id
//   TURN_KEY_TOKEN  optional secret: Cloudflare Realtime TURN API token
//   FILES           KV namespace with the apps that PCs download and update themselves with
//   UPDATE_PUBKEY   optional: overrides the built-in update public key in installers
//   HELPER          optional: who helps, as PCs show it, until a name is set on the page
// A message goes straight down the PC's line, or waits in a D1 mailbox when there is none.
// Media never touches the Worker: it flows browser <-> host over WebRTC (DTLS-SRTP).

const CLIENT_HTML = __CLIENT_HTML__;
const TERM_JS = __TERM_JS__; // worker/term.js, for the page's terminal. A new version of it needs a new address below and in the page.

const RELEASE = ""; // only for tests: where the apps come from while KV has none
const upstream = (name) => RELEASE ? fetch(RELEASE + name, { redirect: "follow", cf: { cacheTtl: 0 } }) : new Response(null, { status: 503 });
// Public half of the update signing key: PCs only install updates signed with the private half.
const UPDATE_PUBKEY = "w7ujVPDvRr888rFh1VXG0oj1d9tTVn9a4sKx2IiQt7s=";
const enc = new TextEncoder();
// ---------------------------------------------------------------- the apps
// They lie in KV: "apps" says what is offered, "bin <sha256>" are the files. tools/release.sh puts them there and signs
// every upload with the update key, so nobody else can, whatever else they know. "win-old" and "linux-old" are 0.6.1 with the
// signature of the key before it: PCs that slept through that version know only the old key and come by it first.
const verOf = (v) => String(v || "").replace(/^linux\//, ""), older = (a, b) => { const x = verOf(a).split(".").map(Number), y = verOf(b).split(".").map(Number); for (let i = 0; i < 3; i++) if ((x[i] || 0) !== (y[i] || 0)) return (x[i] || 0) < (y[i] || 0); return false; };
async function appFor(env, os, has) { // has: the version that asks. undefined: somebody who sets up a new PC
  const all = env.FILES && (await env.FILES.get("apps", "json").catch(() => null)); if (!all?.[os]) return null;
  const old = all[os + "-old"]; return has !== undefined && old && older(has || "0", old.version) ? old : all[os];
}
const appFile = (env, app) => env.FILES.get("bin " + app.sha256, "stream");
async function publishApp(req, env, url) {
  const slot = url.searchParams.get("app") || "", text = req.headers.get("x-manifest") || "", at = +req.headers.get("x-time") || 0, size = Math.trunc(+req.headers.get("x-size")) || 0;
  if (!env.FILES || !["win", "linux", "win-old", "linux-old"].includes(slot)) return json({ error: "no such place" }, 400);
  const raw = (b64) => Uint8Array.from(atob(b64), (c) => c.charCodeAt(0)); let ok = false, m = null;
  if (Math.abs(Date.now() - at) < 300000) try {
    const key = await crypto.subtle.importKey("raw", raw(env.UPDATE_PUBKEY || UPDATE_PUBKEY), { name: "Ed25519" }, false, ["verify"]);
    ok = await crypto.subtle.verify({ name: "Ed25519" }, key, raw(req.headers.get("x-sig") || ""), enc.encode(["neiner-remote-publish", slot, text, size, at].join("\n"))); m = JSON.parse(text);
  } catch { ok = false; }
  if (!ok) return json({ error: "not signed" }, 403);
  if (!/^(linux\/)?\d{1,4}\.\d{1,4}\.\d{1,4}$/.test(m.version) || slot.startsWith("linux") !== m.version.startsWith("linux/") || !/^[0-9a-f]{64}$/.test(m.sha256) || !m.sig) return json({ error: "odd manifest" }, 400);
  if (size < 1e5 || size > 25 * 1048576 || !req.body) return json({ error: "odd size" }, 400);
  const all = (await env.FILES.get("apps", "json")) || {}; if (all[slot] && older(m.version, all[slot].version)) return json({ error: "there is a newer one: " + all[slot].version }, 409);
  const whole = new FixedLengthStream(size), sent = req.body.pipeTo(whole.writable); // half an upload is an error, not a file
  try { await Promise.all([env.FILES.put("bin " + m.sha256, whole.readable), sent]); } catch { return json({ error: "it didn't arrive whole" }, 400); } // the PC checks the bytes against the signed number, so a broken file never runs
  const before = all[slot]; all[slot] = { version: m.version, sha256: m.sha256, sig: m.sig, size, at: Date.now(), last: before && before.sha256 !== m.sha256 ? before.sha256 : before?.last };
  await env.FILES.put("apps", JSON.stringify(all));
  const keep = new Set(Object.values(all).flatMap((a) => ["bin " + a.sha256, "bin " + a.last])); // the one before stays for downloads that are under way
  for (const k of (await env.FILES.list({ prefix: "bin " })).keys) if (!keep.has(k.name)) await env.FILES.delete(k.name);
  return json({ ok: true, version: m.version, apps: Object.fromEntries(Object.entries(all).map(([k, a]) => [k, a.version])) });
}
// ---------------------------------------------------------------- the page as an app
const ICONS = {
  "/icon-192.png": "iVBORw0KGgoAAAANSUhEUgAAAMAAAADABAMAAACg8nE0AAAAMFBMVEVN4KBM3p5K2JpGy5JBu4Y8qXo2lW0ufl0nZk0iV0IdRjcYNSsTJSAOGRgMEBILDRAWGUEZAAADkUlEQVR42u2aTWsTURSGz+SrFjcDKuJuQBtx58JuBKEVf0CpuFZ0qQsV/4E/QPAPKLiUFleC4EdWRXTRgkuFZiUIhWahkjQf4yKTOzfJnXtO5r0Kwskml9PMPL3nvT1PKBOl9HdfFVKAAhSgAAUoQAEKUIACFKAABShAAf8MUFvgs6OXe6ubjuruyh3PVan4NbhNVLk3Wx0+JIruFl+1AOApEVHl2Uz1BRFR9KTwqkj8z5DeMSIiOvN9qtpvtomIlrp4yG/Gbz9aU9WP7TH9OZzBaC274OZU+VZWvQK3qN/IFsd/WtXhyc54sfwbbdFgbkFE1O+4qqUA38y5d2JHMGDbhGZXtwyggwJaTDUuuE4a8qA+WdWPrDFxtj0ZOX1wB3mIVbvaZu8jBRw4x+OAH5pSwDuzum5VP5vVJRSQp7lmVV+Z1To4KoaJ+Y32rfJFc5sP4KjIRikRNXqO8VF8iKQtGpTNWAp460zTjA86hQJazjTfm9UmCEhzwAZ7tMqMijxNe1AMTeerBzG2A3ea+cmpxWCL8jTPLXiIhAAjA7rqkgFdQwHuNCUZy0ZF3uzqoWt8RPsp9sWruzxZ2V+wjpZc46NUi3IZ1BfNWAYoLQMpoLwMZCGXl4Ew5PIyELaovAyEgPIyEALKy0AGAGQg8wEgA9kOABnIAIAMZABABjIAIgPJqEBkIBoViAxELUJkIAIgMhABIBkIQoZkIAkZkoGkRZAMJABIBhIAJAMBAJOBwAeYDAQ7wGQgAGAyEAAwGQgAoAzYUQHKgB8VoAz4FoEy4AGgDHgAKgMuZFQGbMioDNgWoTJgAagMWAAqAw4Ay4DzASwDbgewDDgALAMOAMuAA+Ay8I8KXAbMqMBlwLQIlwEDwGXAAALIwBtyABn4Qw4gA3+LAsjADwggAz8ggAy8gBAy8PoghAy8OwghAy8ghAy8gBAy8AKCyMAzKoLIwDcqgsjA16IgMvABgsjAB+AyXkcBbfMJG7C38CEqPEXm77RhV81ta9JnYop2kDJp1tBnvCJz4FftstnXCvwQWeJsduIaH+UAk/tGG66qPOPCkL+4Mk5/TSI4REOm5sx7hst6dDqGW9S4P/754+nD82D8/ojgFqXdmIjo8ky1lxARXZA/POf5Zvc6Jjo/N5R3EqLmrhzg+/r+afvEjWSu+nWr6qiCTyWQPm+qAAUoQAEKUIACFKAABShAAQpQwH8B+AOltDjT3pMCfgAAAABJRU5ErkJggg==",
  "/icon-512.png": "iVBORw0KGgoAAAANSUhEUgAAAgAAAAIABAMAAAAGVsnJAAAAMFBMVEVN4KBL25xJ05dGypFAt4Q8qns3mG8vgV8nZ00iV0IeSTkXNSsTKCMPGxkMERMLDRBLvS9rAAAJ4klEQVR42u3dT2hcVRTH8fcmk6ZaFyNSWotCsEXdKEGD1l0C2oUiloKCuLCKG7so0YX4Z2fBnVTwD4KlVCgqaDG46SYp2bgrtaC4KdpBEfwTTBb2TzKTeS4CMZN5d96bO+ecd371N7u+cO28T2/OffkmtWmW/L9ftYQABCAAAQhAAAIQgAAEIAABCEAAAhCAAAQgAAEIQAACEIAABCAAAQhAAAIQgAAEIAABCEAAAhCAAAQgAAEIQAACEIAABCAAAQhAAAIQgAAEIAABCEAAAhCAAAQgAAEIQAACEIAABCAAAQhAAAIQgAAEIAABCEAAAhCAAAQgAAEIQAACEIAABCAAAQhAAAIQgAAEIAABCEAAAnh71Sv5XTtfzi/V7jowHbF07ZMLy+neA1Ni7yWr4HV2/e2nL18eeOnnE+sb98iS0HupAuDDDf17vhtsZefYxtL9l2EBTm/af7sGu41jm5beuwQK8GPXZ+Ajgyz9tmvpE5gArYnuGXS0/NKV8a6V6XFIgE+3DOHR8p8EM1uWjiECrDS2HkNPll16recEOyrwhqwfhL5Y3nrlbLPk0jd6rnyM9xzQavS+g+fLLb2e8+YFpkBq+09v/3Bf77Xt10ot/eap3mt7fkP7WuDdnGsrC6V26vGci380wQBap/Ju7b0yS1fzmNZODf2WbD8FrtySd/WmqyWWfn9/3tU7fsXaAV/l/+Eul1h6Mvfqn2CfArP5X+GWGAKd/KWtJhRAe3YQlzJ3ms1iAQSun4tfugAFsDjg9U2vucD1eSiA0LtdK166EL/UEUDoLjrFj0HxSx09B3RuC5x36d+Nohm4LfCB0VWgHdAKnfdZM3YGDr8Dag4OgSQpfBK6dEMAzMUDfB0cDstAAAsaS4EAsniAPg/LDRyA9sXou2iF3z8SQPhD49FLh37/hgCXwm+iCODMDQEQnOTJSPwMRAKIv4vO7I0A0F6I/iGFVvis2wcEEP7QZPzSaRyAPl/0TxUsPR+/1BHAfPxdhEfACBBAnxEwFb+0AdMDgjGg+HtjwRiQJDv+gdkBfSb5zvgZ+GgCA9DnLg5FP0IOPwPtAObi7yL8CJkexAFYiJ/k4aWj4wnKEMweCH4xPHa9IAaEHxRvvgKzA/rEgHp0DCh8hPQEED/JNR+E7QCGmORnNA8BM4AhJvkQj5COAOIneZ8YIPGz/kanQHs0epKvbA9+6M5fYHaATgw4lMAALMZP8vOqM9AKwGkMsANwGgPMhqDXGGC2A7zGADMArzHADMBrDDAD8BoDrIag2xhgtQPcxgAzAK8xwArAbQywAnAbA6wA3MYAo1PAbwww2gF+Y4ARgN8YYATgNwYYAfiNATZD0HEMsNkBjmOADYDjGGAD4DgG2AA4jgEmQ9BzDDDZAZ5jgA2A4xhgAuA5BpgAeI4BJgCeY4DFKeA6BljsANcxwALAdQywAHAdAywAXMcAgyHoOwYY7ADfMcAAwHcMMADwHQMMAHzHAP0h6DwG6O8A5zHAAMB3DNAHcB4D9AGcxwB9AOcxQP0U8B4D1HeA9xigDuA9BqgDeI8B6gDeY4D2EHQfA7R3gPsYoA3gPgZoA7iPAdoA7mOA8hD0HwOUd4D/GKAN4D4GKAP4jwHKAP5jgDKA/xigewoAxADdHQAQA3QBAGKALgBADNAFAIgBqkMQIQao7gCEGKAKgBADVAEQYoAqAEIM0ByCEDFAcwdAxABVAIQYoAkAEQM0ASBigCYARAxQPAUwYoDiDsCIAYoAGDFAEQAjBigCYMQAvSEIEgP0dgBIDNADAIkBegAgMUAPACQGqA1BlBigtgNQYoAeAEgMUANAiQFqACgxQA0AJQZonQIwMUBrB8DEAC0AmBigBQATA7QAYGKA0hDEiQFKOwAnBigB4MQAJQCcGKAEgBMDdIYgUAzQ2QFAMUAJACcG6AAAxQAdAKAYoAMAFANUTgGkGKCyA5BigAoAUgxQAUCKASoASDFAYwhCxQCNHQAVAzQAoGKABgBUDNAAgIoBCkMQKwYo7ACsGKABABUDFACwYoACAFYMUADAigHypwBYDJDfAWAxQB4ALAbIA4DFAHkAsBggPgTRYoD4DkCLAeIAaDFAHAAtBogDoMUA6SEIFwOkdwBcDBAHQIsB0gBwMUAaAC4GSAPAxQDhUwAvBgjvALwYIAyAFwOEAfBigDAAXgyQHYKAMUB2BwDGAFkAwBggCwAYA2QBAGOA6BBEjAGiOwAxBsgCAMYAUQDEGCAKgBgDRAEQY4DkKQAZAyR3AGQMkASAjAGSAJAxQBIAMgYIDkHMGCC4AzBjgCAAZgwQBMCMAYIAmDFAbgiCxgC5HQAaAwQBMGOAHABoDJADAI0BcgCgMUDsFECNAWI7ADUGiAGgxgAxANQYIAaAGgOkhiBsDJDaAbAxQAoANgZIAcDGACkA2BggNARxY4DQDsCNAVIAsDFACAA3BggB4MYAIQDcGCBzCgDHAJkdABwDZACAY4AMAHAMkAEAjgEiQxA5BojsAOQYIAKAHANEAJBjgAgAcgyQGILQMUBiB0DHABEA5BggAbAYPwPnHRwCwwOcQ44BEgDN+EnerDwG6AIU3sXF6EdIDICiSd5pVh4DdAGKJnnHwwwcGiBrRt9FVn0MEHgS7IwER0Arif1iuOgR0tMOSDUmueEhMDxAI3qSp9XHAIkhOB49yVMPM1ARoPAuao3KY4AmQPEkTycqjwGaACWy7riDGTg8wET8XUxUHgMkACbjJ/l05TFAAqAeP8n3OTgEhm+Cge+L1H4qnmSBR8HRVagdUDsYPcnr+UNgNIECSF7IvXp3md13OPfyY2AAD+VefbHM0pdyrx5OoGZA0nkwp+zU/yrz3d32zpz5sW0FbAfUXsm5uKvUd7frMzkXH07AdkDuD/ocnym19OqO3jd0bgpsByRjM2Uu5b62997sbtv7F/kxudd6rrxe9nf/oGcDvJMYvzKB19Y/77HSK9e2PkXsyYxfIn9lZnVX1zRPT5Y/yX6/vfuL6DnjzwCZvy+w7XTXL58b4CTf/X7XL49Y37/Mp0DWeXvTf3H/QEvXNp+ij2fmLxmAbO3Yf/e/NNjS9qsbS5/NYAGyzmfrX/2MvDk43kfrT031tyq4/0zuf6nZPnFhOd37zETE0sUTPzdvnXx6PKngJf+vz4O9agkBCEAAAhCAAAQgAAEIQAACEIAABCAAAQhAAAIQgAAEIAABCEAAAhCAAAQgAAEIQAACEIAABCAAAQhAAAIQgAAEIAABCEAAAhCAAAQgAAEIQAACEIAABCAAAQhAAAIQgAAEIAABCEAAAhCAAAQgAAEIQAACEIAABCAAAQhAAAIQgAAEIAABCEAAAhCAAAQgAAEIQAACEIAABPD2+heRYPOAITOFKgAAAABJRU5ErkJggg==",
  "/badge.png": "iVBORw0KGgoAAAANSUhEUgAAAGAAAABgBAMAAAAQtmoLAAAAMFBMVEUAAAD///////////////////////////////8AAAAAAAAAAAAAAAAAAAAAAAAAAABOBIVFAAAAEHRSTlMA/gowbtGwTpEAAAAAAAAAGvFVowAAAjtJREFUeNrtlzFOHEEQRf/0LjKRmRBrbZjAIbLgAEay5NjiJD4LR+EAFuIIK07QshMHtrR2ACtZsAQ9i+t3VVcNGQGdzPb0vulfPfO/uoGX9hxaZ91Mn/f2vuVt7/2nP78ufeAkA+n32Jm9BnC4fHyY8f9ZBnB/PPY+AMCP/4MGMKwB4O9teeIaADb7K2eGQY4kea8B9HKki4F0BQDYlN7bcll5gKGvNdrW0jurdLAuwA0ApPH97eb2DGcQNewgrmEc+yhLnztvOl1IbiGnswEWcRYDLIL02cBCLt9W37EDjCL+kb4LB+ilsq5eVQ2k83L9CgB4UzqvchvgZ/b1ImmAVVNBNnBHIpZSnw0cSRGzq7pmDfRSRKdWtQl8kcBObgNbEb3U1zmOYxG9WqQWMIogfbZFD8mfPyt/GjOMnr+nwYwQOJWDcwcI/KmBwJ8aCPypARLB+mzADzED8ENMAxwSC+vdpifZTQGRoRVAIcH5YQNBJmkgSD0NUEjcqRBTAIfEkVUzA6E/G0DbnzVAIcH5YQNRiLWAZojVXxaHBOWHPQOHBOWHC8yzzg8biP1ZAbE/KyD2JwNxiFVAHGIVEIdYBQSbDA1MsBsDEwxNQLTJUMCETGJgQuoxEG0yFBBtMhQwxZ8W4PpTAuEmowamhBgBiUQMZogRsCHPr/SeobF14JDIcQ2nsvS5B1haNtap8PHXLgBgXYiuxN6tN8Mgjzzfy2kIXtHXAPBu+yUOANLSPx7TMZhPyC/t2bUH6WC2PT7U6CoAAAAASUVORK5CYII=",
};
const APP = JSON.stringify({
  id: "/", start_url: "/", scope: "/", name: "neiner//remote", short_name: "remote", display: "standalone", background_color: "#0b0d10", theme_color: "#0b0d10",
  icons: [192, 512].flatMap((n) => ["any", "maskable"].map((purpose) => ({ src: `/icon-${n}.png`, sizes: `${n}x${n}`, type: "image/png", purpose }))),
});
// Shows alerts while the page is closed. It stores nothing and never answers for the network, so
// the page itself is always the newest one.
const SW = `
self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));
// A film from a PC: the player asks for pieces of it here, and the page that shows it has the connection.
self.addEventListener("fetch", (e) => {
  const u = new URL(e.request.url), m = u.origin === location.origin && /^\\/_fs\\/([\\w-]+)\\//.exec(u.pathname); if (!m) return;
  e.respondWith((async () => {
    const c = (e.clientId && await self.clients.get(e.clientId)) || null; if (!c) return new Response(null, { status: 404 });
    const ch = new MessageChannel(), said = new Promise((r) => { ch.port1.onmessage = (x) => r(x.data); setTimeout(() => r({ status: 504 }), 60000); });
    e.request.signal?.addEventListener("abort", () => ch.port1.postMessage(1));
    c.postMessage({ nrFs: { key: m[1], range: e.request.headers.get("range") || "bytes=0-" } }, [ch.port2]);
    const p = await said; if (p.status !== 206) return new Response(null, { status: p.status, headers: p.size ? { "content-range": "bytes */" + p.size } : {} });
    return new Response(p.body, { status: 206, headers: { "content-type": p.type, "accept-ranges": "bytes", "cache-control": "no-store", "x-content-type-options": "nosniff", "content-length": String(p.body.byteLength), "content-range": "bytes " + p.from + "-" + (p.from + p.body.byteLength - 1) + "/" + p.size } });
  })());
});
self.addEventListener("push", (e) => e.waitUntil((async () => {
  let m = {}; try { m = e.data.json(); } catch {}
  const open = (await self.clients.matchAll({ type: "window", includeUncontrolled: true })).filter((c) => c.visibilityState === "visible" && c.focused);
  // They're looking at the page, so it says so itself. If it doesn't answer (signed out, say), a notification does.
  const said = await Promise.all(open.map((c) => new Promise((r) => { const ch = new MessageChannel(); ch.port1.onmessage = () => r(true); setTimeout(() => r(false), 700); c.postMessage({ nrPush: m }, [ch.port2]); })));
  if (said.includes(true) && !m.test) return;
  await self.registration.showNotification(m.title || "neiner//remote", {
    body: m.body || "", tag: m.tag || "nr", renotify: true, icon: "/icon-192.png", badge: "/badge.png", data: { host: m.host || "", kind: m.kind || "" },
    requireInteraction: m.kind === "help", vibrate: m.kind === "help" ? [200, 100, 200, 100, 400] : [120],
    actions: m.host ? [{ action: "connect", title: "Connect" }, m.kind === "problem" ? { action: "manage", title: "See what's wrong" } : { action: "chat", title: "Answer" }] : [],
  });
})()));
self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const { host, kind } = e.notification.data || {};
  const go = !host ? "" : e.action || (kind === "chat" ? "chat" : kind === "problem" ? "manage" : kind === "help" ? "chat" : "connect");
  e.waitUntil((async () => {
    const tabs = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    const tab = tabs.find((c) => c.focused) || tabs.find((c) => c.visibilityState === "visible") || tabs[0];
    if (tab) try { await tab.focus(); tab.postMessage({ nrGo: { go, host } }); return; } catch {}
    await self.clients.openWindow(go ? "/#" + go + "=" + encodeURIComponent(host) : "/");
  })());
});`;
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
    await db.prepare("SELECT (SELECT ip FROM hosts LIMIT 1), (SELECT alias FROM hosts LIMIT 1), (SELECT manifest_url FROM release LIMIT 1), (SELECT id FROM cmds LIMIT 1), (SELECT id FROM chat LIMIT 1), (SELECT id FROM msgs LIMIT 1), (SELECT n FROM authfail LIMIT 1), (SELECT v FROM settings LIMIT 1), (SELECT gen FROM pckeys LIMIT 1), (SELECT code FROM enroll LIMIT 1), (SELECT endpoint FROM subs LIMIT 1), (SELECT host FROM watch LIMIT 1), (SELECT gap_n FROM hosts LIMIT 1), (SELECT id FROM sess LIMIT 1)").first();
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
    // settings: totp / totp_pending (sign-in codes, off until set up), pcsecret, sharedoff, vapid, me.
    db.prepare("CREATE TABLE IF NOT EXISTS settings (k TEXT PRIMARY KEY, v TEXT NOT NULL)"),
    // Devices that want alerts, and PCs someone wants to hear about as soon as they're back on.
    db.prepare("CREATE TABLE IF NOT EXISTS subs (endpoint TEXT PRIMARY KEY, p256dh TEXT NOT NULL, auth TEXT NOT NULL, created INTEGER NOT NULL)"),
    // One row per session from the page: when, how the line was, and what went wrong.
    db.prepare("CREATE TABLE IF NOT EXISTS sess (id TEXT PRIMARY KEY, host TEXT NOT NULL, start INTEGER NOT NULL, last INTEGER NOT NULL, body TEXT NOT NULL)"),
    db.prepare("CREATE INDEX IF NOT EXISTS sess_start ON sess (start)"),
    db.prepare("CREATE TABLE IF NOT EXISTS watch (host TEXT PRIMARY KEY, created INTEGER NOT NULL)"),
  ]);
  // manifest_url: when set, the signed manifest is fetched from there instead of
  // the D1 columns. Only used while KV has no apps.
  try { await db.prepare("ALTER TABLE release ADD COLUMN manifest_url TEXT").run(); } catch { /* exists */ }
  // alias: a console-set display name that survives the host re-registering its
  // own name on every poll. Added by migration so existing databases get it.
  try { await db.prepare("ALTER TABLE hosts ADD COLUMN alias TEXT").run(); } catch { /* column already exists */ }
  // ip: last public IP a PC checked in from, so update offers can be gated to
  // networks whose PCs all run the self-healing updater (0.3.11+).
  try { await db.prepare("ALTER TABLE hosts ADD COLUMN ip TEXT").run(); } catch { /* exists */ }
  // gap_n, gap_from, gap_at: how often a PC dropped out lately, since when, and the last time (see GAP).
  for (const c of ["gap_at", "gap_from", "gap_n"]) try { await db.prepare("ALTER TABLE hosts ADD COLUMN " + c + " INTEGER").run(); } catch { /* exists */ }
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
// A short stand-in for a long text, to see whether it changed.
const brief = (t) => { let a = 0x811c9dc5, b = 0x1b873593; for (let i = 0; i < t.length; i++) { const c = t.charCodeAt(i); a = Math.imul(a ^ c, 0x01000193); b = Math.imul(b + c, 0x5bd1e995) ^ b >>> 13; } return (a >>> 0).toString(36) + (b >>> 0).toString(36) + t.length; };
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
    if (url.pathname === "/all") { const text = await req.text(); for (const ws of this.state.getWebSockets()) try { ws.send(text); } catch { /* closing */ } return json({ ok: true }); }
    if (url.pathname === "/online") {
      const on = this.state.getWebSockets().filter((w) => this.fresh(w));
      return json({ ids: [...new Set(on.map((w) => this.state.getTags(w)[0]))], stats: Object.fromEntries(on.map((w) => w.deserializeAttachment()).filter((a) => a?.stats).map((a) => [a.id, a.stats])) });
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
    // How busy the PC is changes every minute, and is kept right here, with its line. The database only hears of what matters: who is
    // signed in, the version, trouble. And of all of it every ten minutes.
    const { stats, ...rest } = m.info && typeof m.info === "object" && !Array.isArray(m.info) ? m.info : {}, a = ws.deserializeAttachment(), now = Date.now(), said = brief(JSON.stringify([m.name, rest]));
    const keep = (more) => { try { ws.serializeAttachment({ ...a, at: now, stats: stats && JSON.stringify(stats).length < 1000 ? stats : undefined, ...more }); } catch { /* too long: then the database has it */ } };
    if (!m.first && stats && a.said === said && now - (a.saved || 0) < 600000) return keep();
    try { // a hiccup in the database must not cost the PC its line; the next heartbeat makes up for it
      await saveHost(this.env.DB, id, m.name, m.info, ip, own).run(); keep({ said, saved: now });
      ws.send('{"msgs":[],"cmds":[],"ok":true}'); // it is on record: only now may a new version call itself working
      if (m.first) { const me = await setting(this.env.DB, "me"); if (me?.name) ws.send(JSON.stringify({ msgs: [], cmds: [], helper: me.name })); }
      if (m.first) await backOn(this.env, id, await this.env.DB.prepare(BACK).bind(id).all());
      for (let more = m.first ? 6 : 0; more > 0; more--) { // just connected: hand over whatever was waiting
        const { msgs, cmds } = await waiting(this.env.DB, id);
        if (msgs.length || cmds.length) try { ws.send(JSON.stringify({ msgs, cmds })); }
        catch (e) { if (cmds.length) await this.env.DB.batch(cmds.map((c) => this.env.DB.prepare("UPDATE cmds SET status = 'queued' WHERE id = ? AND status = 'sent'").bind(c.id))); throw e; } // the line closed: they go with the next one
        if (cmds.length < 5 && msgs.length < 50) break;
      }
    } catch (e) { console.error("heartbeat", id, e?.stack || e); }
  }
  async webSocketClose(ws, code) {
    const { id, at } = ws.deserializeAttachment(), heard = Math.max(at || 0, this.state.getWebSocketAutoResponseTimestamp(ws)?.getTime() || 0);
    if (code === 4000 || this.live(id).some((w) => w !== ws)) return;
    // Give it 15 s to come back before the dashboard calls it offline.
    await this.env.DB.prepare("UPDATE hosts SET last_seen = MIN(MAX(last_seen, ?5), ?2), " + GAP("?4 - COALESCE(gap_at, 0) > ?3") + " WHERE id = ?1").bind(id, Date.now() - ONLINE_MS + 15000, 60000, Date.now(), heard).run();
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
  for (let i = 0; ; i++) try { return (await hubCall(env, "/push", { id, msg })).ok; } catch { if (i) return false; await sleep(250); } // a hiccup, not a PC without a line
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
// A PC that drops out and comes back again and again has a bad connection, and saying so saves its helper a long
// search. Counted in the row that is written anyway: g is what makes it one more, and half an hour of peace ends the count.
const GAP_REST = 1800000;
const GAP = (g) => `gap_n = CASE WHEN ${g} THEN CASE WHEN ?4 - COALESCE(gap_at, 0) < ${GAP_REST} THEN gap_n + 1 ELSE 1 END ELSE gap_n END, ` +
  `gap_from = CASE WHEN ${g} AND ?4 - COALESCE(gap_at, 0) >= ${GAP_REST} THEN ?4 ELSE gap_from END, gap_at = CASE WHEN ${g} THEN ?4 ELSE gap_at END`;
// own: the PC used its own key. If that key's row is gone the PC was removed, and stays removed.
// poll: it checked in by itself, every ~12 s, so 45 s of silence is a gap. A quarter of an hour is a PC that was off.
const saveHost = (db, id, name, info, ip, own, poll) => db
  .prepare("INSERT INTO hosts (id, name, info, last_seen, ip) SELECT ?1, ?2, ?3, ?4, ?5 WHERE ?6 = 0 OR EXISTS (SELECT 1 FROM pckeys WHERE id = ?1) ON CONFLICT(id) DO UPDATE SET name = ?2, info = ?3, last_seen = ?4, ip = ?5, " +
    GAP(`(?7 = 1 AND hosts.last_seen BETWEEN ?4 - 900000 AND ?4 - ${ONLINE_MS} AND ?4 - COALESCE(gap_at, 0) > 60000)`) + " WHERE hosts.last_seen < ?4 - 20000 OR hosts.info IS NOT ?3 OR hosts.name IS NOT ?2")
  .bind(id, (typeof name === "string" && name.trim() || id).slice(0, 80), packInfo(info), Date.now(), ip || "", own ? 1 : 0, poll ? 1 : 0);
// Commands wait up to ten minutes for a PC to come back, but restarting, shutting down or signing
// someone out only makes sense right now, not when the PC happens to turn up later.
const CMDS = "UPDATE cmds SET status = 'sent' WHERE id IN (SELECT id FROM cmds WHERE host = ?1 AND status = 'queued' AND created > ?2 - CASE WHEN cmd IN ('reboot', 'shutdown', 'logoff', 'lock', 'kill', 'end', 'fix', 'programs', 'history', 'checkup', 'peek', 'captest', 'stats', 'processes', 'services') THEN 60000 ELSE 600000 END ORDER BY id LIMIT 5) RETURNING id, cmd, arg";
async function waiting(db, id) {
  const [mail, cmds] = await db.batch([db.prepare(CLAIM).bind("host:" + id), db.prepare(CMDS).bind(id, Date.now())]);
  return { msgs: claimed(mail.results), cmds: cmds.results };
}
// Who is on right now: PCs with an open line, plus those that checked in lately.
async function markOnline(env, rows) {
  if (!env.HUB) return rows;
  try {
    const now = Date.now(), on = await hubCall(env, "/online"), ids = new Set(on.ids);
    for (const h of rows) if (ids.has(h.id)) { h.last_seen = Math.max(h.last_seen, now); if (on.stats?.[h.id] && h.info && typeof h.info === "object") h.info.stats = on.stats[h.id]; }
  } catch { /* check-in times still tell */ }
  return rows;
}

// ---------------------------------------------------------------- alerts on phones and computers
// Web Push: the text is encrypted for the one device it goes to (RFC 8291), so the service that
// carries it can't read it. The server's own key pair is made the first time and kept in settings.
const b64u = (b) => btoa(String.fromCharCode(...new Uint8Array(b))).replace(/[+/=]/g, (c) => ({ "+": "-", "/": "_", "=": "" })[c]);
const unb64u = (t) => Uint8Array.from(atob(String(t).replace(/-/g, "+").replace(/_/g, "/")), (c) => c.charCodeAt(0));
const PUSH_HOSTS = /^(fcm\.googleapis\.com|updates\.push\.services\.mozilla\.com|web\.push\.apple\.com|[a-z0-9-]+\.notify\.windows\.com)$/;
const EC = (name) => ({ name, namedCurve: "P-256" });
let vapid = null;
async function getVapid(db) {
  if (vapid) return vapid;
  let v = await setting(db, "vapid");
  if (!v) {
    const k = await crypto.subtle.generateKey(EC("ECDSA"), true, ["sign", "verify"]);
    await db.prepare("INSERT OR IGNORE INTO settings (k, v) VALUES ('vapid', ?)").bind(JSON.stringify({ jwk: await crypto.subtle.exportKey("jwk", k.privateKey), pub: b64u(await crypto.subtle.exportKey("raw", k.publicKey)) })).run();
    v = await setting(db, "vapid"); // two servers may have made one at the same time: the first counts
  }
  return (vapid = { pub: v.pub, key: await crypto.subtle.importKey("jwk", v.jwk, EC("ECDSA"), false, ["sign"]), jwt: new Map() });
}
async function vapidHeader(db, aud) {
  const v = await getVapid(db), now = Math.floor(Date.now() / 1000);
  let j = v.jwt.get(aud);
  if (!j || j.exp - now < 3600) {
    const exp = now + 12 * 3600, head = b64u(enc.encode(JSON.stringify({ typ: "JWT", alg: "ES256" }))) + "." + b64u(enc.encode(JSON.stringify({ aud, exp, sub: "https://remote.neiner.cyou" })));
    j = { exp, t: head + "." + b64u(await crypto.subtle.sign({ name: "ECDSA", hash: "SHA-256" }, v.key, enc.encode(head))) };
    v.jwt.set(aud, j);
  }
  return `vapid t=${j.t}, k=${v.pub}`;
}
const join = (...parts) => { const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0)); let o = 0; for (const p of parts) { out.set(p, o); o += p.length; } return out; };
async function mac256(key, data) { return new Uint8Array(await crypto.subtle.sign("HMAC", await crypto.subtle.importKey("raw", key, { name: "HMAC", hash: "SHA-256" }, false, ["sign"]), data)); }
async function sealFor(sub, text) {
  const theirs = unb64u(sub.p256dh), one = new Uint8Array([1]);
  const pair = await crypto.subtle.generateKey(EC("ECDH"), true, ["deriveBits"]), ours = new Uint8Array(await crypto.subtle.exportKey("raw", pair.publicKey));
  const shared = new Uint8Array(await crypto.subtle.deriveBits({ name: "ECDH", public: await crypto.subtle.importKey("raw", theirs, EC("ECDH"), false, []) }, pair.privateKey, 256));
  const ikm = await mac256(await mac256(unb64u(sub.auth), shared), join(enc.encode("WebPush: info\0"), theirs, ours, one));
  const salt = crypto.getRandomValues(new Uint8Array(16)), prk = await mac256(salt, ikm);
  const cek = (await mac256(prk, join(enc.encode("Content-Encoding: aes128gcm\0"), one))).slice(0, 16), iv = (await mac256(prk, join(enc.encode("Content-Encoding: nonce\0"), one))).slice(0, 12);
  const body = new Uint8Array(await crypto.subtle.encrypt({ name: "AES-GCM", iv }, await crypto.subtle.importKey("raw", cek, "AES-GCM", false, ["encrypt"]), join(enc.encode(text), new Uint8Array([2]))));
  return join(salt, new Uint8Array([0, 0, 16, 0, 65]), ours, body);
}
// Sends one alert to every device that wants them. Returns how many took it.
async function tell(env, m, only) {
  const db = env.DB, results = (await db.prepare("SELECT endpoint, p256dh, auth FROM subs ORDER BY created DESC LIMIT 10").all()).results.filter((s) => !only || s.endpoint === only);
  if (!results.length) return 0;
  const text = JSON.stringify(m), gone = [];
  const sent = await Promise.all(results.map(async (s) => {
    try {
      const r = await fetch(s.endpoint, { method: "POST", signal: AbortSignal.timeout(5000), body: await sealFor(s, text),
        headers: { authorization: await vapidHeader(db, new URL(s.endpoint).origin), "content-encoding": "aes128gcm", "content-type": "application/octet-stream", ttl: m.kind === "help" ? "14400" : "86400", urgency: m.kind === "help" ? "high" : "normal" } });
      if (r.status === 404 || r.status === 410) gone.push(s.endpoint); // alerts were turned off there
      else if (!r.ok) console.error("alert", new URL(s.endpoint).host, r.status, (await r.text()).slice(0, 200));
      return r.ok;
    } catch (e) { console.error("alert", e?.message || e); return false; }
  }));
  if (gone.length) await db.batch(gone.map((e) => db.prepare("DELETE FROM subs WHERE endpoint = ?").bind(e)));
  return sent.filter(Boolean).length;
}
const pcName = async (db, id) => { const h = await db.prepare("SELECT COALESCE(NULLIF(alias,''), name) AS n FROM hosts WHERE id = ?").bind(id).first(); return h?.n || "A PC"; };
// "Tell me when it's back on" is asked for once and answered once.
const BACK = "DELETE FROM watch WHERE host = ? RETURNING host";
async function backOn(env, id, rows) {
  if (!rows.results?.length) return;
  const told = await tell(env, { kind: "on", host: id, tag: "on-" + id, title: (await pcName(env.DB, id)) + " is back on", body: "You asked to be told. Tap to connect." });
  // Nobody could be reached just now: it stays asked for, until the next time this PC connects.
  if (!told) await env.DB.prepare("INSERT INTO watch (host, created) SELECT ?1, ?2 WHERE EXISTS (SELECT 1 FROM subs) ON CONFLICT(host) DO NOTHING").bind(id, Date.now()).run();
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
const helperName = async (env, db) => (await setting(db, "me"))?.name || env.HELPER || ""; // who helps, as the PCs show it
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
  const c = await db.prepare("SELECT count(*) AS n FROM msgs WHERE box = ? AND created > ?").bind(box, Date.now() - 2 * 60000).first(); // what the sweep hasn't got to yet doesn't count
  if (c && c.n >= 200) return;
  await db.prepare("INSERT INTO msgs (box, body, created) VALUES (?, ?, ?)").bind(box, JSON.stringify(body), Date.now()).run();
}
// Long poll: check the box every `every` ms for up to `wait` ms. Rows are claimed atomically
// (DELETE ... RETURNING) so two pollers on one box can never both receive a message.
// Query budget per invocation stays under 45 (free plan allows 50).
const CLAIM = "DELETE FROM msgs WHERE id IN (SELECT id FROM msgs WHERE box = ?1 ORDER BY id LIMIT 50) RETURNING id, body, created";
const claimed = (rows) => rows.sort((a, b) => a.id - b.id).map((r) => ({ ...JSON.parse(r.body), age: Date.now() - r.created }));
// soon: look this often at first, then less and less. Whoever waits for a picture notices half a second.
async function take(db, box, wait, every, soon = every) {
  const end = Date.now() + wait;
  for (let i = 0; i < 40; i++) {
    const peek = await db.prepare("SELECT 1 FROM msgs WHERE box = ? LIMIT 1").bind(box).first();
    if (peek) {
      const { results } = await db
        .prepare(CLAIM)
        .bind(box)
        .all();
      if (results.length) return claimed(results);
    }
    if (Date.now() + soon > end) break;
    await sleep(soon); soon = Math.min(every, soon * 1.35);
  }
  return [];
}

async function look(db, box, after, wait, every, soon) {
  const end = Date.now() + wait, q = db.prepare("SELECT id, body, created FROM msgs WHERE box = ?1 AND id > ?2 ORDER BY id LIMIT 50").bind(box, after);
  for (let i = 0; i < 40; i++) {
    const { results } = await q.all();
    if (results.length || Date.now() + soon > end) return results;
    await sleep(soon); soon = Math.min(every, soon * 1.35);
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
  db.prepare("DELETE FROM cmds WHERE created < ?1 OR (cmd IN ('peek', 'programs', 'history') AND created < ?2)").bind(now - 7 * 86400000, now - 300000),
  db.prepare("DELETE FROM chat WHERE created < ?").bind(now - 90 * 86400000),
  db.prepare("DELETE FROM watch WHERE created < ?").bind(now - 7 * 86400000),
  db.prepare("DELETE FROM sess WHERE start < ?").bind(now - 90 * 86400000),
]);

// A call for help is over once somebody connects, writes back or waves it off, on any device.
// upto: the last one they could have seen. One that came in since stays open.
const answered = (db, id, upto) => db.prepare("UPDATE chat SET who = 'them' WHERE host = ?1 AND who = 'help' AND id <= ?2").bind(id, Number(upto) || 9e15).run();

// Queues a tile command and nudges the PC's open check-in, so it runs in about 2 s instead of
// waiting for the next one. Agents ignore a message without a session id, old ones included.
// Returns 0 for a PC that isn't in the list (any more).
async function queueCmd(env, host, cmd, arg) {
  const db = env.DB, r = await db.prepare("INSERT INTO cmds (host, cmd, arg, status, created) SELECT ?1, ?2, ?3, 'queued', ?4 WHERE EXISTS (SELECT 1 FROM hosts WHERE id = ?1) RETURNING id").bind(host, cmd, arg, Date.now()).first();
  if (!r) return 0;
  // Claimed before it is sent, like everywhere else: a PC that connects in this very moment can't get it twice.
  if (!(await db.prepare("UPDATE cmds SET status = 'sent' WHERE id = ? AND status = 'queued' RETURNING id").bind(r.id).first())) return r.id;
  const msg = { msgs: [], cmds: [{ id: r.id, cmd, arg }] };
  if (await push(env, host, msg)) return r.id;
  await db.prepare("UPDATE cmds SET status = 'queued' WHERE id = ? AND status = 'sent'").bind(r.id).run();
  await put(db, "host:" + host, { t: "wake" });
  return r.id;
}

// ---------------------------------------------------------------- ICE
let iceCache = null; // { at, list } per isolate; TURN credentials live 24h, we refresh after 6h
// One bad entry makes a browser refuse to connect at all.
const ROUTE = /^(stun|stuns|turn|turns):(\[[0-9a-f:.]+\]|[a-z0-9][a-z0-9._-]*)(:\d{1,5})?(\?transport=(udp|tcp))?$/i;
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
          const urls = [].concat(s.urls || []).filter((u) => ROUTE.test(u) && !/:53(\?|$)/.test(u)); // browsers block port 53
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

// ---------------------------------------------------------------- setting up a PC
const dashed = (code) => code.match(/.{4}/g).join("-");
async function newCode(env, db, name) {
  const code = randB32(12);
  await db.batch([db.prepare("DELETE FROM enroll WHERE exp < ?").bind(Date.now()),
    db.prepare("INSERT INTO enroll (code, name, exp) VALUES (?, ?, ?)").bind(await codeHash(env, code), String(name || "").trim().slice(0, 60) || "My PC", Date.now() + 7 * 864e5)]);
  return dashed(code);
}
async function installer(code, env) {
  const app = await appFor(env, "win"), file = app && (await appFile(env, app)); let up; if (file) up = { ok: true, body: file, headers: new Headers({ "content-length": String(app.size) }) }; else try { up = await upstream("/neiner-remote.exe"); } catch { up = { ok: false, status: "no answer" }; }
  if (!up.ok || !up.body) return new Response("Couldn't get the installer (" + up.status + "). Try again in a minute.", { status: 502 });
  return new Response(up.body, { headers: { "content-type": "application/octet-stream", "x-setup-code": code, "content-disposition": `attachment; filename="neiner-remote-setup-${code}.exe"`, "cache-control": "no-store", "x-robots-tag": "noindex" } });
}
// Counts wrong setup codes from one address: ten, then ten minutes' pause.
async function codeGuard(db, req) {
  const ip = "enroll " + (req.headers.get("cf-connecting-ip") || "?"), now = Date.now(), row = await db.prepare("SELECT n, until FROM authfail WHERE ip = ?").bind(ip).first();
  return { stop: !!row && row.n >= 10 && row.until > now - 600000, wrong: () => db.prepare("INSERT INTO authfail (ip, n, until) VALUES (?1, 1, ?2) ON CONFLICT(ip) DO UPDATE SET n = n + 1, until = ?2").bind(ip, now).run() };
}
const cleanCode = (t) => String(t || "").toUpperCase().replace(/[018]/g, (c) => ({ 0: "O", 1: "I", 8: "B" })[c]).replace(/[^A-Z2-7]/g, ""); // codes have no 0, 1 or 8, so those are misread letters
// /l/CODE is the same for Linux: a script to run as root. The code can only be letters and digits, so nothing else gets into it.
async function linuxSetup(req, env, db, path) {
  const code = cleanCode(path.split("/")[2]), sh = (t, status = 200) => new Response(t, { status, headers: { "content-type": "text/x-shellscript; charset=utf-8", "cache-control": "no-store", "x-robots-tag": "noindex", "x-content-type-options": "nosniff" } });
  const say = (t) => sh(`echo; echo "${t}"; echo; exit 1\n`); // 200, or curl -f would keep the reason to itself
  const guard = await codeGuard(db, req);
  if (guard.stop) return say("Too many commands from here didn't work. Try again in ten minutes.");
  const row = code.length === 12 && (await db.prepare("SELECT pc FROM enroll WHERE code = ? AND exp > ?").bind(await codeHash(env, code), Date.now()).first());
  if (!row) { await guard.wrong(); return say("This command is too old or a part of it is missing. Get a new one from Add a PC on the dashboard."); }
  return sh(`#!/bin/bash
# Sets up neiner//remote on this Linux machine. Take it off again with: sudo neiner-remote uninstall
main() {
  set -eu
  [ "$(id -u)" = 0 ] || { echo "Setup needs root. Run the command with sudo in front of bash."; exit 1; }
  [ "$(uname -s)" = Linux ] || { echo "This command is for Linux."; exit 1; }
  case "$(uname -m)" in x86_64|amd64) A=amd64;; *) echo "neiner//remote runs on 64-bit Intel and AMD machines so far, not on $(uname -m)."; exit 1;; esac
  [ -d /run/systemd/system ] || { echo "This Linux doesn't use systemd, which neiner//remote needs."; exit 1; }
  D=$(mktemp -d); trap 'rm -rf "$D"' EXIT
  echo "Getting neiner//remote..."
  URL="${new URL(req.url).origin}/dl/neiner-remote-linux-$A"
  if command -v curl >/dev/null; then curl -fsSL --retry 3 -o "$D/neiner-remote" "$URL"; else wget -q -O "$D/neiner-remote" "$URL"; fi || { echo "The download didn't work. Check the internet connection and run the command again."; exit 1; }
  chmod 755 "$D/neiner-remote"
  install -d -m 755 /opt/neiner-remote; cp "$D/neiner-remote" /opt/neiner-remote/setup; chmod 755 /opt/neiner-remote/setup # /tmp may not allow programs
  /opt/neiner-remote/setup install -server "${new URL(req.url).origin}" -code "${dashed(code)}" || { X=$?; rm -f /opt/neiner-remote/setup; exit $X; }
  rm -f /opt/neiner-remote/setup
}
main </dev/null # all of it is here before any of it runs
`);
}
const html = (t) => String(t).replace(/[&<>"']/g, (c) => "&#" + c.charCodeAt(0) + ";");
// /get/CODE is what gets sent to a parent: one button and three steps, no sign-in, no script.
async function getPage(req, env, db, path) {
  const [, , raw, file] = path.split("/"), code = cleanCode(raw), me = await helperName(env, db), who = html(me || "The person who sent you this link"), whom = html(me || "the person who sent you this link");
  const page = (title, body, status = 200) => new Response(`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex"><meta name="color-scheme" content="light dark"><title>${title}</title><link rel="icon" href="/icon-192.png"><meta property="og:title" content="${title}"><meta property="og:description" content="Open this on the computer that needs help."><style>
:root{--bg:#f6f7f8;--card:#fff;--ink:#14171c;--dim:#59616d;--line:#dde1e6;--acc:#0a7a4b;--on:#fff}@media(prefers-color-scheme:dark){:root{--bg:#0b0d10;--card:#14171c;--ink:#e7eaee;--dim:#9aa3af;--line:#262b34;--acc:#4de0a0;--on:#04130c}}
*{box-sizing:border-box}body{margin:0;background:var(--bg);color:var(--ink);font:18px/1.55 system-ui,"Segoe UI",sans-serif}main{max-width:600px;margin:0 auto;padding:max(6vh,24px) 20px 48px}h1{font-size:30px;line-height:1.2;margin:0 0 12px;text-wrap:balance}p{margin:0 0 20px;color:var(--dim)}
.go{display:block;padding:18px 24px;border-radius:12px;background:var(--acc);color:var(--on);font-size:21px;font-weight:650;text-align:center;text-decoration:none}.go:focus-visible{outline:3px solid var(--ink);outline-offset:3px}
ol{list-style:none;margin:28px 0;padding:0;counter-reset:s}li{counter-increment:s;position:relative;padding:18px 20px 18px 68px;margin-bottom:12px;background:var(--card);border:1px solid var(--line);border-radius:12px}li::before{content:counter(s);position:absolute;left:18px;top:17px;width:32px;height:32px;border-radius:50%;background:var(--ink);color:var(--bg);font-weight:650;line-height:32px;text-align:center}li b,.box b{display:block}li span{color:var(--dim)}.box{padding:18px 20px;background:var(--card);border:1px solid var(--line);border-radius:12px}.box span{font:600 19px/1.6 ui-monospace,Consolas,monospace;overflow-wrap:anywhere}small{display:block;color:var(--dim);font-size:15px}</style></head><body><main>${body}</main></body></html>`,
    { status, headers: { "content-type": "text/html; charset=utf-8", "cache-control": "no-store", "referrer-policy": "no-referrer", "x-content-type-options": "nosniff", "x-frame-options": "DENY", "strict-transport-security": "max-age=31536000", "content-security-policy": "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'" } });
  const guard = await codeGuard(db, req);
  if (guard.stop) return page("Try again in a few minutes", `<h1>Try again in a few minutes</h1><p>Too many links from here didn't work.</p>`, 429);
  const row = code.length === 12 && (await db.prepare("SELECT pc FROM enroll WHERE code = ? AND exp > ?").bind(await codeHash(env, code), Date.now()).first());
  if (!row) { await guard.wrong(); return page("This link doesn't work any more", `<h1>This link doesn't work any more</h1><p>It's too old, or a part of it got lost on the way. Ask ${whom} to send you a new one.</p>`, 404); }
  if (row.pc) return page("This link was already used", `<h1>This link was already used</h1><p>If this computer has a small pill icon by the clock, you're all set. Otherwise ask ${whom} to send you a new link: each one works for one computer.</p>`, 410);
  if (file) return installer(dashed(code), env);
  const ua = req.headers.get("user-agent") || "", title = `Let ${me ? who : "someone you trust"} help with this computer`;
  if (/Linux/.test(ua) && !/Android/.test(ua)) return page(title, `<h1>${title}</h1><p>Open a terminal on it and run this command. It asks for the password of that machine.</p><div class="box"><b>Command</b><span>curl -fsSL ${html(new URL(req.url).origin)}/l/${dashed(code)} | sudo bash</span></div><ol><li><b>That's all</b><span>It says when it's done. ${who} can then see this screen and open a terminal on it.</span></li></ol><small>This is only for this machine and works for seven days. Didn't expect it? Close this page, nothing has happened yet.</small>`);
  if (!/Windows NT/.test(ua) || /Phone|Xbox/.test(ua)) return page(title, `<h1>Open this on the computer that needs help</h1><p>This page sets up a Windows PC, so it has to be opened there. The easiest way is to send yourself the link by email and open that email on the PC.</p><div class="box"><b>Or type this address on that PC</b><span>${html(new URL(req.url).host)}/get/${dashed(code)}</span></div>`);
  return page(title, `<h1>${title}</h1><p>${who} can then see this screen and help from far away. You always see it when someone is connected, and you can stop it at any time.</p><a class="go" href="/get/${dashed(code)}/setup">Download</a><ol><li><b>Open the file you just downloaded</b><span>It's in the top right corner of this window, or in your Downloads folder.</span></li><li><b>If Windows says it protected your PC</b><span>Click <strong>More info</strong>, then <strong>Run anyway</strong>. It says that about files it hasn't seen often.</span></li><li><b>Click Yes when Windows asks</b><span>That's all. A small pill icon shows up by the clock.</span></li></ol><small>This link is only for this computer and works for seven days. Didn't expect it? Close this page, nothing has happened yet.</small>`);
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
            "font-src 'self'; manifest-src 'self'; worker-src 'self'; form-action 'none'; frame-src 'self' blob:; frame-ancestors 'self'; base-uri 'none'",
        },
      });
    }
    if (ICONS[p]) return new Response(unb64u(ICONS[p]), { headers: { "content-type": "image/png", "cache-control": "public, max-age=604800" } });
    if (p === "/app.webmanifest") return new Response(APP, { headers: { "content-type": "application/manifest+json", "cache-control": "public, max-age=86400" } });
    if (p === "/term-6.0.0.js") return new Response(TERM_JS, { headers: { "content-type": "text/javascript; charset=utf-8", "cache-control": "public, max-age=31536000, immutable", "x-content-type-options": "nosniff" } });
    if (p === "/sw.js") return new Response(SW, { headers: { "content-type": "text/javascript; charset=utf-8", "cache-control": "no-cache", "x-content-type-options": "nosniff", "content-security-policy": "default-src 'none'" } });
    if (p === "/dl/neiner-remote-linux-amd64" && req.method === "GET") {
      const app = await appFor(env, "linux"), f = app && (await appFile(env, app)), head = { "content-type": "application/octet-stream", "cache-control": "no-store" };
      if (f) return new Response(f, { headers: { ...head, "content-length": String(app.size) } });
      const up = await upstream("/neiner-remote-linux-amd64"); return up.ok ? new Response(up.body, { headers: head }) : new Response("upstream " + up.status, { status: 502 });
    }
    if (p === "/dl/publish" && req.method === "POST") return publishApp(req, env, url);
    if (p.startsWith("/l/") && env.DB && req.method === "GET") { await ensureSchema(env.DB); return linuxSetup(req, env, env.DB, p); }
    if (p.startsWith("/get/") && env.DB && (req.method === "GET" || req.method === "HEAD")) { await ensureSchema(env.DB); return getPage(req, env, env.DB, p); }
    if (p === "/up") { try { await env.DB.prepare("SELECT 1").first(); return new Response("ok", { headers: { "cache-control": "no-store" } }); } catch { return new Response("no", { status: 503 }); } }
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
    for (const k in body) { // {"toString":1} and the like can't be turned into text: that is a bad request, not a crash
      const v = body[k];
      if (v && typeof v === "object" && typeof v.toString !== "function") return json({ error: "bad request" }, 400);
    }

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
      const guard = await codeGuard(db, req), now = Date.now();
      if (guard.stop) return json({ error: "Too many tries. Wait ten minutes." }, 429);
      const code = cleanCode(body.code);
      // The same PC may use its code again (setup was interrupted); another PC may not.
      const hit = code.length === 12 && validId(body.id) && (await db.prepare("UPDATE enroll SET pc = ?2 WHERE code = ?1 AND exp > ?3 AND (pc IS NULL OR pc = ?2) RETURNING name")
        .bind(await codeHash(env, code), body.id, now).first());
      if (!hit) {
        await guard.wrong();
        return json({ error: "That setup code isn't valid any more. Download a new installer." }, 403);
      }
      return json({ key: await issuePcKey(db, body.id), name: hit.name, helper: await helperName(env, db) });
    }
    const host = await hostAuth(req, env, db, p === "/api/host/ws");
    const isHost = !!host;
    const isClient = !isHost && (await clientOK(req, env));
    if (!isHost && !isClient) return json({ error: "unauthorized" }, 401);

    if (p === "/api/ice") return json({ iceServers: await iceServers(env) });

    if (isClient) {
      if (p === "/api/hosts") {
        if (Math.random() < 0.05) ctx.waitUntil(housekeeping(db).catch(() => {}));
        const { results } = await db.prepare("SELECT id, name, alias, info, last_seen, ip, gap_n, gap_from, gap_at, (SELECT MAX(c.id) FROM chat c WHERE c.host = hosts.id AND c.who <> 'me') AS chat, " +
          "(SELECT MAX(c.created) FROM chat c WHERE c.host = hosts.id AND c.who = 'help' AND c.created > ?1) AS help, (SELECT MAX(c.id) FROM chat c WHERE c.host = hosts.id AND c.who = 'help') AS help_id, (SELECT 1 FROM watch w WHERE w.host = hosts.id) AS watch FROM hosts ORDER BY COALESCE(NULLIF(alias,''), name) COLLATE NOCASE").bind(Date.now() - 86400000).all();
        const now = Date.now();
        for (const h of results) h.info = parseInfo(h.info);
        await markOnline(env, results);
        const shaky = results.filter((h) => h.gap_n >= 3 && now - h.gap_at < GAP_REST), label = (h) => (h.alias && h.alias.trim()) || h.name;
        return json({
          me: await helperName(env, db),
          hosts: results.map((h) => {
            const age = Math.max(0, now - h.last_seen);
            return { id: h.id, name: (h.alias && h.alias.trim()) || h.name, realName: h.name, info: h.info, online: age < ONLINE_MS, age, chat: h.chat || 0, help: h.help ? Math.max(0, now - h.help) : undefined, helpId: h.help ? h.help_id : undefined, watch: !!h.watch, drops: shaky.includes(h) ? { n: h.gap_n, for: now - h.gap_from, too: shaky.filter((x) => x !== h && x.ip && x.ip === h.ip).map(label).slice(0, 3) } : undefined, wake: age >= ONLINE_MS && wakers(results, h, now).length > 0 };
          }),
        });
      }
      // Tile actions: queue a command for a PC, and read recent results.
      if (p === "/api/hosts/cmd" && req.method === "POST") {
        const allowed = ["peek", "captest", "stats", "lock", "message", "reboot", "shutdown", "logoff", "restart-agent", "check-update", "getlog", "run", "processes", "kill", "services", "programs", "end", "history", "checkup", "fix", "helpicon"];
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
        const macs = [...new Set([h.info.mac, ...(Array.isArray(h.info.wol?.macs) ? h.info.wol.macs : [])].filter((m) => typeof m === "string" && /^[0-9a-f:]{17}$/i.test(m)).map((m) => m.toLowerCase()))].slice(0, 3); // every card it could hear it on
        for (const b of by) for (const m of macs) await queueCmd(env, b.id, "wake", m);
        return json({ ok: true, by: by[0].alias || by[0].name });
      }
      // One command's result. A screen picture is deleted as it is handed over: nothing keeps it.
      if (p === "/api/hosts/cmdget") {
        const c = await db.prepare("SELECT cmd, status, result FROM cmds WHERE id = ?").bind(Number(body.cmdId) || 0).first();
        if (!c) return json({ error: "gone" }, 404);
        if (["peek", "programs", "history"].includes(c.cmd) && c.result) await db.prepare("DELETE FROM cmds WHERE id = ?").bind(Number(body.cmdId) || 0).run();
        return json(c);
      }
      // The name PCs show for whoever helps. PCs with an open line hear about it right away.
      if (p === "/api/me") {
        const name = String(body.name || "").replace(/[\u0000-\u001f\u007f]/g, " ").trim().slice(0, 40);
        if (!name) return json({ error: "Type a name first." }, 400);
        await putSetting(db, "me", { name });
        if (env.HUB) ctx.waitUntil(hubCall(env, "/all", { msgs: [], cmds: [], helper: name }).catch(() => {}));
        return json({ me: name });
      }
      // Alerts for the device that asks. Its address comes from the browser and is only ever a push service.
      if (p === "/api/alerts") {
        const e = String(body.endpoint || "").slice(0, 1000);
        if (body.act === "on") {
          let u; try { u = new URL(e); } catch { /* checked below */ }
          if (!u || u.protocol !== "https:" || !PUSH_HOSTS.test(u.host)) return json({ error: "Alerts don't work in this browser." }, 400);
          try { if (unb64u(body.p256dh).length !== 65 || unb64u(body.auth).length !== 16) throw 0; } catch { return json({ error: "This browser's alert key is damaged. Turn alerts off and on again." }, 400); }
          await db.batch([db.prepare("INSERT INTO subs (endpoint, p256dh, auth, created) VALUES (?1, ?2, ?3, ?4) ON CONFLICT(endpoint) DO UPDATE SET p256dh = ?2, auth = ?3, created = ?4").bind(e, String(body.p256dh), String(body.auth), Date.now()),
            db.prepare("DELETE FROM subs WHERE endpoint NOT IN (SELECT endpoint FROM subs ORDER BY created DESC LIMIT 10)")]);
        }
        if (body.act === "off") await db.prepare("DELETE FROM subs WHERE endpoint = ?").bind(e).run();
        if (body.act === "test") {
          if (!(await mayTry(db, "alerttest", 10))) return json({ error: "That's a lot of tests. Wait a few minutes." }, 429);
          return json({ told: await tell(env, { kind: "test", test: true, tag: "test", title: "Alerts work", body: "This is how you'll hear about it when someone needs help." }, e) });
        }
        return json({ key: (await getVapid(db)).pub, on: !!(e && (await db.prepare("SELECT 1 FROM subs WHERE endpoint = ?").bind(e).first())) });
      }
      if (p === "/api/log") {
        if (body.act === "put") {
          const r = body.rec, now = Date.now(), n = (v) => Number.isFinite(v) ? v : 0;
          if (!r || typeof r !== "object" || !/^[0-9a-f]{18}$/.test(r.id) || !Array.isArray(r.ev)) return json({ error: "bad log" }, 400);
          // By this clock, not the device's, which may be wrong.
          const last = Math.min(now, now - Math.max(0, n(r.now) - n(r.last))), start = Math.max(last - 7 * 86400000, last - Math.max(0, n(r.last) - n(r.start)));
          const keep = { ...r, start: undefined, last: undefined, now: undefined };
          let text = JSON.stringify(keep);
          while (text.length > 20000 && keep.ev.length) { keep.ev = keep.ev.slice(0, Math.floor(keep.ev.length / 2)); text = JSON.stringify(keep); }
          if (text.length > 20000) return json({ error: "bad log" }, 400);
          await db.prepare("INSERT INTO sess (id, host, start, last, body) VALUES (?1, ?2, ?3, ?4, ?5) ON CONFLICT(id) DO UPDATE SET last = ?4, body = ?5 WHERE ?6 >= COALESCE(json_extract(body, '$.seq'), 0)").bind(r.id, String(r.host || "").slice(0, 80), start, last, text, n(r.seq)).run(); // two can overtake each other on the way
          return json({ ok: true });
        }
        const q = body.host ? db.prepare("SELECT id, host, start, last, body FROM sess WHERE host = ?1 ORDER BY start DESC LIMIT 60").bind(String(body.host)) : db.prepare("SELECT id, host, start, last, body FROM sess ORDER BY start DESC LIMIT 60");
        return json({ log: (await q.all()).results.map((x) => ({ ...parseInfo(x.body), id: x.id, host: x.host, start: x.start, last: x.last })) });
      }
      if (p === "/api/hosts/watch") {
        const id = String(body.id || "");
        if (body.on) await db.prepare("INSERT INTO watch (host, created) SELECT ?1, ?2 WHERE EXISTS (SELECT 1 FROM hosts WHERE id = ?1) ON CONFLICT(host) DO UPDATE SET created = ?2").bind(id, Date.now()).run();
        else await db.prepare("DELETE FROM watch WHERE host = ?").bind(id).run();
        return json({ ok: true });
      }
      if (p === "/api/hosts/chat") {
        const hid = String(body.id || ""), text = String(body.text || "").trim().slice(0, 1000);
        if (body.seen) await answered(db, hid, body.upto);
        if (text) {
          const h = await db.prepare("SELECT id, info, last_seen FROM hosts WHERE id = ?").bind(hid).first();
          if (h && Date.now() - h.last_seen >= ONLINE_MS) await markOnline(env, [h]);
          if (!h || Date.now() - h.last_seen >= ONLINE_MS) return json({ error: "That PC is offline, so the message can't get there." }, 409);
          // PCs from before 0.3.15 have no chat window; they show it as a pop-up.
          const v = String(parseInfo(h.info).version || "0").split(".").map(Number);
          const canChat = v[0] > 0 || v[1] > 3 || (v[1] === 3 && v[2] >= 15);
          await db.prepare("INSERT INTO chat (host, who, body, created) VALUES (?, 'me', ?, ?)").bind(hid, text, Date.now()).run();
          await queueCmd(env, hid, canChat ? "chat" : "message", text);
          await answered(db, hid);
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
        const { results } = await db.prepare("SELECT id, cmd, arg, status, result, created, done FROM cmds WHERE host = ? AND cmd NOT IN ('peek', 'chat', 'wake', 'programs', 'history', 'checkup') ORDER BY id DESC LIMIT 20").bind(hid).all();
        // The longest command may take 90 s. After three minutes without an answer there won't be one.
        for (const c of results) if (c.status === "sent" && Date.now() - c.created > 180000) c.status = "lost";
        const last = await db.prepare("SELECT result FROM cmds WHERE host = ? AND cmd = 'checkup' AND status = 'done' ORDER BY id DESC LIMIT 1").bind(hid).first();
        return json({ cmds: results, checkup: last?.result || null });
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
        const app = await appFor(env, "win"); if (app) return json({ release: { version: app.version, bin_url: "", updated: app.at } });
        const r = await db.prepare("SELECT version, bin_url, updated, manifest_url FROM release WHERE id = 1").first();
        if (r?.manifest_url) try { // what is really published, not what was written down last time
          const up = await fetch(r.manifest_url, { redirect: "follow", signal: AbortSignal.timeout(4000), cf: { cacheTtl: 300, cacheEverything: true } });
          const v = up.ok && (await up.json()).version;
          if (/^\d{1,4}(\.\d{1,4}){1,3}$/.test(v || "") && v !== r.version) { r.version = v; ctx.waitUntil(db.prepare("UPDATE release SET version = ? WHERE id = 1").bind(v).run().catch(() => {})); }
        } catch { /* it is slow or down: the last known version will do */ }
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
          "ON CONFLICT(id) DO UPDATE SET version = ?1, sha256 = ?2, sig = ?3, bin_url = ?4, updated = ?5, manifest_url = NULL"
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
        if (Math.random() < 0.05) ctx.waitUntil(housekeeping(db).catch(() => {})); // a session can be all there is for hours
        return json({ sid, sidTok: await sidToken(env, sid) });
      }
      if (p === "/api/client/send") {
        if (!safeEqual(String(body.sidTok || ""), await sidToken(env, String(body.sid || "")))) return json({ error: "bad session" }, 403);
        await toHost(env, String(body.host), { t: body.bye ? "bye" : "signal", sid: body.sid, data: body.data });
        return json({ ok: true });
      }
      if (p === "/api/client/poll") {
        if (!safeEqual(String(body.sidTok || ""), await sidToken(env, String(body.sid || "")))) return json({ error: "bad session" }, 403);
        // A page that stops listening can leave a request behind that still waits here. It must not take what the next one is
        // waiting for, so pages say what they have (after) and nothing is gone by being read. The sweep clears up.
        const box = "client:" + body.sid;
        if (!Number.isSafeInteger(body.after)) return json({ msgs: await take(db, box, 8000, 800, 120) }); // a page from before 0.6.7
        const rows = await look(db, box, body.after, 8000, 800, 120);
        return json({ msgs: claimed(rows), at: rows.reduce((m, r) => Math.max(m, r.id), body.after) });
      }
      if (p === "/api/hosts/forget") {
        const id = String(body.id || "");
        await db.batch([db.prepare("DELETE FROM hosts WHERE id = ?").bind(id), db.prepare("DELETE FROM pckeys WHERE id = ?").bind(id), db.prepare("DELETE FROM chat WHERE host = ?").bind(id), db.prepare("DELETE FROM cmds WHERE host = ?").bind(id), db.prepare("DELETE FROM sess WHERE host = ?").bind(id), db.prepare("DELETE FROM watch WHERE host = ?").bind(id)]);
        genCache.delete(id);
        if (env.HUB) try { await hubCall(env, "/drop?id=" + encodeURIComponent(id)); } catch { /* its key is gone either way */ }
        return json({ ok: true });
      }
      // Installer download. The file is the same signed-off release for every PC (Windows judges a
      // download by its fingerprint, so a unique file each time would always look suspicious). What
      // makes it this PC's is a one-time setup code in the file name; no key is in the download.
      if (p === "/api/installer" && req.method === "GET") return installer(await newCode(env, db, url.searchParams.get("name")), env);
      // The same thing as a link to send to whoever sits at that PC.
      if (p === "/api/installer/link") { const code = await newCode(env, db, body.name); return json({ code, url: url.origin + "/get/" + code, linux: `curl -fsSL ${url.origin}/l/${code} | sudo bash` }); }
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
        const [, cmdRows, mail, back] = await db.batch([saveHost(db, hid, body.name, body.info, req.headers.get("cf-connecting-ip"), !!host.id, true), db.prepare(CMDS).bind(hid, now), db.prepare(CLAIM).bind(box), db.prepare(BACK).bind(hid)]);
        if (back.results.length) ctx.waitUntil(backOn(env, hid, back).catch(() => {}));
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
        const hid = String(body.id).slice(0, 128), now = Date.now(), help = body.help === true;
        const n = (await db.prepare("SELECT COUNT(*) AS n FROM chat WHERE host = ? AND who <> 'me' AND created > ?").bind(hid, now - 60000).first()).n;
        if (n >= 30) return json({ error: "Too many messages at once. Wait a minute." }, 429);
        // The PC asks again when it didn't hear back, though the first one may have got here.
        const twice = help && (await db.prepare("SELECT 1 FROM chat WHERE host = ? AND who = 'help' AND body = ? AND created > ?").bind(hid, text, now - 25000).first());
        if (!twice) await db.prepare("INSERT INTO chat (host, who, body, created) VALUES (?, ?, ?, ?)").bind(hid, help ? "help" : "them", text, now).run();
        const name = await pcName(db, hid), alert = help ? { kind: "help", host: hid, tag: "help-" + hid, title: name + " asks for help", body: "Tap to answer, or connect right away." } : { kind: "chat", host: hid, tag: "chat-" + hid, title: name, body: text.slice(0, 300) };
        if (!help) { ctx.waitUntil(tell(env, alert).catch(() => {})); return json({ ok: true }); }
        return json({ ok: true, told: await tell(env, alert).catch(() => 0) }); // the person is waiting to hear whether it got through
      }
      // Why this PC is about to be gone, or that its app was taken away. It lies in the status until the PC reports again.
      if (p === "/api/host/bye") {
        const hid = String(body.id || "").slice(0, 128), why = String(body.why || "");
        if (!hid || !["sleep", "off", "stopped", "defender", "gone"].includes(why)) return json({ error: "id and why required" }, 400);
        const r = await db.prepare("UPDATE hosts SET info = json_set(CASE WHEN json_valid(info) THEN info ELSE '{}' END, '$.bye', ?2) WHERE id = ?1 AND (json_valid(info) = 0 OR json_extract(info, '$.bye') IS NOT ?2)").bind(hid, why).run();
        if (r.meta?.changes && (why === "defender" || why === "gone") && (await mayTry(db, "alert " + hid, 12)))
          ctx.waitUntil((async () => tell(env, { kind: "problem", host: hid, tag: "gone-" + hid, title: (await pcName(db, hid)) + (why === "defender" ? ": Windows Defender removed neiner//remote" : ": neiner//remote is gone from that PC"), body: "It can't come back by itself. The dashboard says what to do." }))().catch(() => {}));
        return json({ ok: true });
      }
      // The PC's daily checkup found something serious.
      if (p === "/api/host/alert") {
        const hid = String(body.id || "").slice(0, 128), title = String(body.title || "").trim().slice(0, 120);
        if (!hid || !title) return json({ error: "id and title required" }, 400);
        if (!(await mayTry(db, "alert " + hid, 12))) return json({ error: "Too many alerts." }, 429);
        ctx.waitUntil((async () => tell(env, { kind: "problem", host: hid, tag: "p-" + hid + "-" + String(body.key || "").slice(0, 30), title: (await pcName(db, hid)) + ": " + title, body: String(body.text || "").slice(0, 300) }))().catch(() => {}));
        return json({ ok: true });
      }
      if (p === "/api/host/send") {
        await put(db, "client:" + body.sid, { t: "signal", data: body.data });
        return json({ ok: true });
      }
      // Signed self-update. The apps lie in KV, see "the apps" above. D1's release row is what came before that. The agent verifies the Ed25519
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
          const { results: same } = await db.prepare("SELECT info FROM hosts WHERE ip = ? AND last_seen > ?").bind(cip, Date.now() - 25 * 60000).all();
          allowed = same.length > 0 && same.every((h) => { try { return vge(parseInfo(h.info).version); } catch { return false; } });
        }
        if (!allowed) return json({ error: "no release for this agent" }, 404);
        const app = await appFor(env, url.searchParams.get("os") === "linux" ? "linux" : "win", av || "");
        if (app) return json({ version: app.version, sha256: app.sha256, sig: app.sig });
        if (url.searchParams.get("os") === "linux") { // signed on its own, with "linux/" in front of the version
          const up = await upstream("/manifest-linux.json");
          return up.ok ? new Response(up.body, { headers: { "content-type": "application/json", "cache-control": "no-store" } }) : json({ error: "no release" }, 404);
        }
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
        const app = await appFor(env, url.searchParams.get("os") === "linux" ? "linux" : "win", req.headers.get("x-agent-version") || ""), f = app && (await appFile(env, app));
        if (f) return new Response(f, { headers: { "content-type": "application/octet-stream", "content-length": String(app.size), "cache-control": "no-store" } });
        if (url.searchParams.get("os") === "linux") {
          const up = await upstream("/neiner-remote-linux-amd64");
          return up.ok ? new Response(up.body, { headers: { "content-type": "application/octet-stream", "cache-control": "no-store" } }) : new Response("upstream " + up.status, { status: 502 });
        }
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
