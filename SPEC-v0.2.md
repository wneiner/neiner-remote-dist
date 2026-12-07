# NEINER//REMOTE v0.2 – integration contract

This file is the single source of truth for the cross-component protocol after the v0.2 audit pass.
Agent (Go/C++), client (worker/client.html) and Worker (worker/worker.src.js) must all match it.
version string: "0.2.0" everywhere (agent main.go `version`, client footer/More panel, README "v0.2").

## Worker HTTP API (owned by Worker; callers must match)

Auth: `Authorization: Bearer <HOST_KEY>` for host routes, `Bearer <client token>` for client routes. `/api/ice` accepts both.

| Route | Body | Response |
|---|---|---|
| POST /api/login | {password} | {token} / 401 {error} |
| GET /api/ice | – | {iceServers:[{urls:[..],username?,credential?}]} (cached in Worker 6h) |
| GET /api/hosts | – | {hosts:[{id,name,info,online,age}]} `age` = ms since last check-in, computed by Worker. online = age < 45000 |
| POST /api/hosts/forget | {id} | {ok} |
| POST /api/client/connect | {host, opts} | {sid} or 409 {error:"offline", age} if host age >= 45000 |
| POST /api/client/send | {host, sid, data} or {host, sid, bye:true} | {ok} |
| POST /api/client/poll | {sid} | {msgs:[{t:"signal", data, age}]} long-poll ≤ 8s, 250ms cadence |
| POST /api/host/poll | {id, name, info:{version, monitors, viewers, user}} | {msgs:[{t:"connect"\|"signal"\|"bye", sid, opts?, data?, age}]} long-poll ≤ 12s, 300ms cadence |
| POST /api/host/send | {id, sid, data} | {ok} |

`age` on every message = ms since it was queued. Host MUST ignore `connect` with age > 30000.
`info.user` = console user name (e.g. "Mom") or "" when nobody is signed in.

## Signaling data (inside `data`)

client → host:
- `{type:"answer", sdp}` sent immediately after setLocalDescription (no gathering wait)
- `{type:"cand", c:{candidate, sdpMid, sdpMLineIndex, usernameFragment}}` trickled browser candidates; host calls AddICECandidate (queue until remote description set). `c:null` = end of candidates (ignore).

host → client:
- `{type:"offer", sdp}` (host still waits for gathering, but SettingEngine STUN gather timeout = 1500ms, overall wait cap 2500ms)
- `{type:"error", msg}` human-readable

## Data channels (host creates; labels unchanged)

`ctl` (reliable JSON), `input` (unordered, maxRetransmits 0, binary), `keys` (reliable binary), `file` (reliable).

### ctl client → host
- `{cmd:"settings", fps, kbps, maxw, maxh, monitor, audio}` (maxw/maxh: 0 = native. Client derives maxh from the selected monitor's aspect; host additionally treats them as a box)
- `{cmd:"cad"}`, `{cmd:"lock"}`, `{cmd:"clip", text}`, `{cmd:"keyframe"}`, `{cmd:"block", on}`, `{cmd:"ping", ts}` (client sends ping every 1000ms; host uses it as a liveness watchdog)
- `{cmd:"bye"}` client is leaving on purpose (host closes this peer immediately)

### ctl host → client
- `{t:"info", name, version, monitors:[{i,name,x,y,w,h,primary}], monitor (effective, clamped), settings:{monitor,fps,kbps,maxw,maxh,audio}, w, h (source px, desktop orientation), outw, outh, encoder, hw, desktop ("Default"|"Winlogon"|...), secure (bool: desktop != "Default"), blocked (bool), viewers (int), user}`
  Sent on ctl open, after every capture (re)open, after settings change, after block change, after cad, on viewer join/leave.
- `{t:"toast", level:"info"|"warn"|"error", msg}` human-readable, no raw Go errors
- `{t:"clip", text}`
- `{t:"shape", id, w, h, hx, hy, rgba}` id = hex FNV-1a 64 of rgba; client caches by id. Host re-sends last shape to a newly opened ctl.
- `{t:"hstats", fps, kbps, target}` every 1s (kbps numbers, client shows Mbps)
- `{t:"pong", ts}`
- `{t:"bye", reason}` host is closing this peer (shutdown/agent restart/viewer kicked by the person at the PC)

### input/keys binary (unchanged layouts)
1 abs u16 x,u16 y | 2 rel i16 dx,i16 dy | 3 button u8 btn,u8 down,u8 hasPos,u16 x,u16 y | 4 wheel i16 dy,i16 dx | 5 key u8 down,u16 sc | 6 text utf8 | 7 release all.
Host→client on `input`: `0x81, u16 x, u16 y, u8 visible` where x,y = HOTSPOT position normalized as `(px+0.5)/size*65535`. Host re-sends every 250ms even if unchanged, and immediately to a new peer.

### file channel
client → host: `{put:name, size, dir?}` + binary chunks + `{end:true}` | `{cancel:true}` (host aborts current upload/download, deletes partial upload) | `{ls:path}` | `{get:path}`
host → client: `{ls, parent, entries:[{name,dir,size,mod}], error?}` | `{meta:name, size}` chunks `{end:true}` | `{error}` (human readable) | `{put_ok:path, name}` after a verified upload (got == size), or `{error}` if sizes mismatch.
Host serializes downloads (one at a time; a new `get` while busy -> `{error:"Another download is in progress"}`). Client also queues.

## Behavioral contracts
- Blocked input is ALWAYS released when: the blocking viewer leaves/closes, viewers reaches 0, no ping from any viewer for 5s, or on agent shutdown.
- Host shows an on-screen banner on the user's desktop while viewers > 0: "<helper> is connected to this PC" with a "Disconnect" button that closes all peers (each gets ctl bye reason "disconnected by the person at the PC"). Banner excluded from capture (WDA_EXCLUDEFROMCAPTURE). helper name from config field `helper` (default "Support"). Also keeps the PC awake (SetThreadExecutionState) while viewers > 0.
- Settings are shared by all viewers on a host (documented); info includes `viewers` so the UI can warn.
