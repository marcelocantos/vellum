# Steady-state pass: vellum

Date: 2026-12-09. Lens: steady-state, version 1. Product kind: long-running
localhost daemon (Markdown view server and its HTTP MCP listener).
Repository: vellum. Branch: filler/lens-steady-state-2026-12-09.
This pass changes no product code and files no bullseye targets.

## Question

What does `serve-view` cost the machine while nothing is happening, and
does that cost stay flat?

## Binary

The running binaries do not come from current master. Both are dirty
builds of `bc38e5682ff1` (v0.50.0, "wider T3 document cards",
2026-12-01T13:14:36Z), reported by `go version -m` as
`v0.49.1-0.20261201131436-bc38e5682ff1+dirty` with `vcs.modified=true`.
`vellum version` on each prints 0.50.0, which is still `const version`
on master. Master `c5b8515` is three commits later; the diff is release
notes, CLAUDE.md, the Scoop manifest, bullseye.yaml and
`scripts/release-publish.sh`. No view-server code. The dirty trees that
were compiled are not recoverable from the binaries. Measured anyway.
Source citations below are master, which matches the committed product
code of that revision.

| Role | LaunchAgent | PID | Command | Build |
|---|---|---|---|---|
| Idle | `vellum-view-release` | 8231 | `/Users/marcelo/.local/libexec/pinned/vellum/bin/vellum-bin serve-view --addr 127.0.0.1:18744` | trimpath, file mtime 2026-12-02T20:41:51, 18970864 bytes. `VELLUM_T3_ADDR=off`. HOME `/Users/marcelo/.local/state/vellum-release/home`. |
| As running | `vellum-view` | 8234 | `/Users/marcelo/work/github.com/marcelocantos/vellum/vellum serve-view` | no trimpath, file mtime 2026-12-09T05:57:55 (the restart; `launchd/run-view.sh` signs before exec), 26410224 bytes. Listens on 127.0.0.1:18742 and the T3 plugin on 127.0.0.1:18747. |

Neither process was stopped, signalled, or attached to. No second
instance was started: the release agent already is the idle case.

## Method

cv job 752, pool `default`, label `vellum steady-state sample`, exit 0.
Script `.lens/sample.py` (not committed). First ps tick
2026-12-09T08:14:29Z, last ps tick 2026-12-09T08:44:29Z (1800.1 s, 31
ticks). Done file 2026-12-09T08:45:13Z.

Every 60 seconds, before any probe that runs for longer: `ps -o
etime,utime,stime,time,rss,vsz,state`, `ps -M` thread count, `lsof -nP`,
`pgrep -P` children, log size. Every fifth tick, after that snapshot,
`top -l 2 -s 30 -pid <pid> -stats pid,idlew,csw,cpu` for both pids in
parallel. The lens command is `pid,idlew`; `csw` and `cpu` were added
so a zero idle-wakeup count on a busy host could be read against
context switches. The idle-wakeup number is still the second sample.
`footprint -p` at ticks 0, 15 and 30, after the ps snapshot.

Host: `hw.ncpu` 16. One-minute load average across the 31 ticks: min
37.46, median 77.44, max 209.21. The first top sample's own header
showed about 55% CPU idle, so a process could have been charged an
idle wakeup. The sampler itself (ps, lsof, top, footprint) is inside
the CPU totals below and was not subtracted.

Loadmon `GET /v1/processes` and `GET /v1/lives?limit=1000` on
2026-12-09 contained no vellum process. Loadmon stores a process only
in minutes when it is notable (100 ms of CPU, 1 MiB of disk or
network, or at least 64 MiB that moved 10%). These processes sit under
that line, so there is no multi-day series. Uptime at the first tick
was 13:16:41 (47801 s) and 13:16:42.

## Baseline

CPU time is `ps` `time` (user + system). Per hour is the 1800.1 s
delta scaled by 3600/1800.1. Lifetime per hour divides the first tick's
CPU time by the elapsed time at that tick, which includes startup.

| Number | Release, no client (8231) | Dev, clients connected (8234) |
|---|---|---|
| CPU over the 30 min | 0.75 s → 0.78 s, delta 0.030 s (user 0.020, system 0.000) | 4.85 s → 5.10 s, delta 0.250 s (user 0.150, system 0.100) |
| CPU seconds per hour, this window | 0.060 | 0.500 |
| CPU seconds per hour, lifetime | 0.056 (0.75 s / 47801 s) | 0.365 (4.85 s / 47802 s) |
| `top` CPU, second sample | 0.0 on all 7 samples | 0.0 on all 7 samples |
| Idle wakeups, second sample of a 30 s `top` | 0, 0, 0, 0, 0, 0, 0 | 0, 0, 0, 0, 0, 0, 0 |
| Context switches over the half hour | 21114 → 22149, +1035, 0.57/s | 194683 → 204931, +10248, 5.7/s |
| Context switches inside each 30 s window | 10, 0, 0, 0, 0, 37, 0 | 104, 215, 80, 118, 132, 487, 175 |
| RSS | 22912 KB on all 31 ticks. Slope 0 | 30048 → 30416 KB. Two steps (+224 KB by minute 10, +144 KB when connections rose to 20–23), then flat. Least-squares slope 624 KB/h through those steps |
| `footprint` phys / peak | 11 MB / 12 MB at minutes 0, 15 and 30 | 13 MB / 14 MB at minutes 0, 15 and 30 |
| Threads (`ps -M`, header excluded) | 11, all state `S`, every tick | 12, all state `S`, every tick |
| kqueue fds | 1 (the Go netpoller) | 1 |
| Listen sockets | 1 (18744) | 2 (18742, 18747) |
| Established TCP | 0 on all 31 ticks | 8–23. Clients were T3 Code, Cursor (`2.1.332`) and Grok. No browser was opened for this pass |
| Document or extra directory fds | none | none |
| Child processes | none | none |
| Log | 8691 bytes, mtime 2026-12-09 05:57:53 local, unchanged | 20968 bytes, mtime 2026-12-09 05:57:56 local, unchanged |
| State | `S` on all 31 ticks | `S` on all 31 ticks |

A `+` on some `top` csw cells means the counter moved during the
sample. The half-hour rise uses the first number of the first sample
and the last number of the last sample.

View caches had no file mtime inside 08:14:29Z–08:45:13Z.
`~/Library/Caches/vellum` newest file is `view/mru.json` at
2026-12-03T09:08:54Z (57 files). The release HOME cache newest file is
`view/mru.json` at 2026-12-02T09:44:12Z (33 files).
`~/.local/state/vellum-release/import-cache` is empty.

The release lifetime rate (0.056 CPU-s/h) matches the 30-minute rate
(0.060). Startup is not a hidden spike on top of a quieter steady
state. The dev window (0.50 CPU-s/h) is a bit above its lifetime
(0.37) while its connection count climbed from 11 to a peak of 23.

## File watches and rendering

Neither process watched a file and neither rendered.

`serve-view` blocks in `ListenAndServe` after one stat of each
configured folder (`cmd/vellum/main.go`, `runServeView`). The only
production ticker in the module is the WebSocket ping in
`viewer/watch.go` (`DefaultWatchHeartbeat`, 5 minutes), and it is
created inside `handleWatch` after a client has subscribed. `join`
starts `pathMachine.run` for the first subscriber; `leave` calls
`halt` when the last one goes. On macOS the watch is a kqueue
(`viewer/watch_darwin.go`, `openPathSource`) that holds an fd on the
file or on the nearest existing directory. An active watch would show
up in `lsof` as that fd and as a second kqueue. Both processes had one
kqueue and no such fd at all 31 ticks, including while the dev server
had 8–23 TCP sessions. Those sessions are not file watches.

HTML and PDF renders run on the request that asks for them
(`viewer/server.go`, `cachedHTML` / `renderMarkdown`; `viewer/actions.go`
for PDF). Nothing walks documents on a timer. A render that needs
WeasyPrint, pandoc or mmdc would be a child process. There were none.
The release server had no TCP session at any sample, so it had no
request in flight once a minute for half an hour. A request that
started and finished inside a gap would have to fit in the 0.030 s of
CPU the whole half hour contains, and it would have had to avoid the
log and the cache directory, neither of which changed. The dev
server's 0.250 s is the same bound for every connected IDE session
together.

## Findings

Ranked by share of the idle cost.

1. **The idle cost is the sleeping process.** Release, with no client:
   0.060 CPU-seconds per hour, 0 idle wakeups on seven 30-second
   samples, RSS fixed at 22912 KB, physical footprint 11 MB (peak 12
   MB, unchanged across 13.3 h of uptime as well as across the half
   hour). No ticker, no watch, no child, no cache write. There is no
   product loop left to remove. Mechanical follow-up is a ratchet, not
   a code change.

2. **Connected clients do not, by themselves, cause watches or
   renders.** The dev server held T3, Cursor and Grok sessions the
   whole window and still had no document fd, no second kqueue and no
   child. Its extra cost against the idle server is about 0.44
   CPU-seconds per hour, about 5 extra context switches per second,
   one thread, and 2 MB of footprint. RSS moved 368 KB in two steps
   and then sat still; the lifetime footprint peak is 14 MB against a
   current 13 MB, so the 624 KB/h least-squares line does not describe
   the 13-hour life. Not a leak on this evidence. No change proposed.

## Proposed targets

Desired states for intake. Not filed.

1. **Ratchet. Mechanical.** An idle `serve-view`, temporary home, no
   client, sampled the way this pass sampled the release process,
   stays inside the floor:
   - at most 0.12 CPU-seconds per hour (observed 0.060; `ps` time
     resolves 0.01 s, which over 10 minutes is 0.06 CPU-s/h, so the
     ceiling is the observation plus one quantum)
   - at most one idle wakeup in the second sample of `top -l 2 -s 30
     -pid <pid> -stats pid,idlew` (observed 0 on all seven samples;
     the count is an integer, so one is the next quantum)
   - physical footprint at most 13 MB (observed 11, peak 12; `footprint`
     reports whole megabytes)
   - RSS at the end within 256 KB of the first-minute RSS (observed
     delta 0; the connected server's steps were 16–224 KB)

   The 10-minute form of this runs under `cv gate`. It adds about 10
   minutes of wall time and needs no device. One run is the whole
   spread this pass has; do not tighten the quanta until a second run
   exists. Trade-off: a gate that takes longer, against a floor that
   otherwise has nothing to stop it rising.

2. **Four-hour slope. Mechanical.** A detached cv job, not `cv gate`,
   runs the same idle server for 4 hours and asserts that the
   `footprint` peak stays within 1 MB of the 10-minute peak. Not run
   here. The 13.3-hour release process is one life at 11 MB with peak
   12 MB, which is consistent with that bound and is not a substitute
   for the job.

## Not measured

- Three idle runs. One 30-minute run, plus the 13.3-hour cumulative
  CPU time of the same life.
- A 4-hour footprint slope. Loadmon has no series (see Method).
- Disk bytes per hour. No Loadmon series and no `fs_usage` (that needs
  root). Cache mtimes are a proxy: nothing was written during the
  window, which does not count bytes.
- A synthetic typical load. The dev server's existing sessions are
  the load the machine was already giving it. This pass opened no
  viewer and sent no request.

## Seen, not examined

- `viewer/fit.go` `diagramFit` stores into `s.fits` (`sync.Map`) keyed
  by fragment id, with no size or age limit. `fileFit` rechecks mtime
  and size but never deletes a key. Both run only on a request. Idle
  RSS did not move, and the dev footprint peak stayed 14 MB, so this
  map's share of the idle cost was not observed.
- The on-disk view cache is pruned when a render writes
  (`CacheMaxBytes` 50 MiB in `viewer/viewer.go`). The recent list is
  capped at 20 (`viewer/home.go`). Neither runs without a render.
- Off macOS, `viewer/watch_other.go` stats the path on a 400 ms timer,
  and only while a subscriber exists. Darwin uses kqueue. Not measured.
- `git log --grep` for CPU, battery, leak and wake found no commit
  whose subject is idle cost. Hits were incidental words in other
  changes.
