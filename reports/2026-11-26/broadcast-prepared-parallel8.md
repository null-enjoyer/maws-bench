# maws-bench report

[All reports and export notes](README.md) · [HTML](broadcast-prepared-parallel8.html) · [Data](data.zip)

| field | value |
|---|---|
| host | linux/amd64 (kernel 7.3.5) |
| os | NixOS 26.11 (Zokor) |
| go | go1.27.4 |
| preset | broadcast-prepared-parallel8 |
| run settings | broadcast-fanout=parallel-8, broadcast-method=prepared, broadcast-probes=16, churn-timing=ready-workers, echo-client=baseline, engine-acceptors=2, engine-admission=http, engine-spin=disabled, engine-spin-budget=0, engine-workers=16, server-keepalive=disabled |
| cpu | AMD Ryzen 9 9950X 16-Core Processor |
| cpu topology | 16 cores / 32 threads / 1 socket, SMT on |
| cpu max freq | 5.76 GHz |
| cpu governor | performance |
| cpus / GOMAXPROCS | 32 / 32 |
| memory | 60.2 GiB |
| transparent hugepages | madvise |
| GOGC | 100 |
| fd limit | 2000500 |
| somaxconn | 16384 |
| netdev_max_backlog | 65536 |
| conntrack | 7 / 2000500 in use |
| conntrack timeouts | close 10s / time-wait 120s / fin-wait 120s |
| ephemeral ports | 1024-65535 |
| lib versions | coder v1.8.15, fib v1.8.0, gobwas v1.5.0, gorilla v1.5.3, gws v1.10.2, maws unreleased, nbio v1.7.2 |
| generated | 2026-11-26T04:15:24Z |
| harness git sha | b8a2466c348c6da8719d872de4a2bf83bf1215ba |
| source github.com/null-enjoyer/maws | 1cc88c748cb0660be2fbcb5b1cda013cc61cacef (dirty), sha256 17e6e5629f7929ef06ab42b48168efe00d10e28ab0d545695d2ea6a9f237c2e5 |

## Preset

_The exact preset parameters this run was launched with (resolved from `presets.yml`)._

```yaml
broadcast-prepared-parallel8:
  base_epoll: maws-engine
  base_gpc: maws-conn
  broadcast-fanout: parallel-8
  broadcast-method: prepared
  broadcast-probes: "16"
  churn-timing: ready-workers
  duration: 15s
  echo-client: baseline
  engine-acceptors: "2"
  engine-admission: http
  engine-spin: disabled
  engine-workers: "16"
  libs: [ maws-engine, maws-conn, fib, gorilla ]
  reps: 3
  server-keepalive: disabled
  warmup: 3s
  workloads:
    broadcast:
      cells:
        - { connections: 5000, message-size: 16KiB, rate: 4 }
      compression: [ raw, deflate ]
      payload: [ json ]
```

## Overview

The maws-bench harness measures 4 Go WebSocket libraries across 1 workload. The server and the load generator run as separate processes over loopback TCP; each cell is the median of repeated runs. When the load generator cannot sustain the offered rate the cell is load-limited and tagged accordingly (see the reading legend below).

Comparison groups:

- **event loop** (by concurrency model):
  - maws-engine (baseline)
  - fib
- **goroutine per conn** (by concurrency model):
  - maws-conn (baseline)
  - gorilla

Workloads: Broadcast fan-out.

Reading the tables:

| notation | meaning |
|---|---|
| **bold** | Group best or statistical tie (overlapping intervals). An uncertain, untied leader gets no bold at all. |
| `x1.30` | Value / group baseline (`x1.00`). Compare only within a group. No `x` means absolute. Intervals exclude baseline uncertainty, except on the baseline itself. |
| `+30%` / `-18%` / `~tie` | In the Results overview, positive favors the baseline, negative favors the named rival. `~tie`: overlapping intervals. `or worse`: a bound on the comparison. |
| `±x%` / `(range)` | Interval half-width relative to the median. `(range)`: retained-run min-max (2-5 runs). Otherwise: bootstrap 95% CI (>5 runs). |
| `⚠noisy` | High variability, filtered outliers or multiple clusters. |
| `[k/n reps filtered]` / `[n=k/n]` | Outliers dropped, or retained/attempted count. Intervals use retained runs. Ranking also checks the full range. |
| `hi \| lo ⚠bimodal (a+b reps)` | Two distinct clusters, shown as medians and repeat counts. |
| `≈0 B` / `≈0` | Below the allocation measurement floor, not a proven zero. |
| `✗ skip (why)` / `✗ fail (why)` | Skip: not run. Fail: unusable measurement. Reason in parentheses. |
| `▲ server_saturated` | Server backlog exceeded the allowed limit. Excluded from ranking. |
| `(floor)` / `(ceiling)` / `(under-load)` / `~ client_bound` / `load-limited` | Load-generator limit. `(floor)`/`(ceiling)` are ranked bounds: actual performance may be better. `(under-load)` is unranked. `client_bound` has no value. `load-limited`: no Results comparison. |
| `-` | The library did not run this case. |

## Results

_Baseline vs. the rival in parentheses, where available._

- Broadcast fan-out: delivery p99 at offered publish rate (lower is better)

| workload | params | event loop | goroutine per conn |
| --- | --- | --- | --- |
| Broadcast fan-out | raw | maws-engine ~tie (fib) | maws-conn ~tie (gorilla) |
| Broadcast fan-out | deflate stdlib go1.27.4 level 1 threshold 1B window 15 no context takeover | maws-engine +2% (fib) | maws-conn ~tie (gorilla) |

## Broadcast fan-out

_delivery p99 at offered publish rate (lower is better)._

- **event loop**:
  - maws-engine
  - fib
- **goroutine per conn**:
  - maws-conn
  - gorilla
- **All cells**:
  - broadcast prepared
  - parallel-8 (queue 16) application fan-out
  - 16 echo probes
  - server keepalive disabled
  - json
  - 16KiB
  - 5000 conns
  - 4/s

| params | maws-engine | fib | maws-conn | gorilla |
| --- | --- | --- | --- | --- |
| raw | **26.61ms** ±1% (range) | **27.25ms** ±1% (range) | **26.66ms** [1/3 reps filtered] | **26.66ms** [1/3 reps filtered] |
| deflate stdlib go1.27.4 level 1 threshold 1B window 15 no context takeover | **35.06ms** | 35.75ms | **36.80ms** | **36.63ms** ±1% (range) |

_in-window deliveries/s (higher is better)._

| params | maws-engine | fib | maws-conn | gorilla |
| --- | --- | --- | --- | --- |
| raw | **20.00k/s** | **20.00k/s** | **20.00k/s** | **20.00k/s** |
| deflate stdlib go1.27.4 level 1 threshold 1B window 15 no context takeover | **20.00k/s** | **20.00k/s** | **20.00k/s** | **20.00k/s** |

_delivery p50 (lower is better)._

| params | maws-engine | fib | maws-conn | gorilla |
| --- | --- | --- | --- | --- |
| raw | **11.62ms** ±3% (range) | **11.56ms** ±2% (range) | **11.77ms** | **11.85ms** [1/3 reps filtered] |
| deflate stdlib go1.27.4 level 1 threshold 1B window 15 no context takeover | 13.25ms | **13.06ms** | **13.07ms** [1/3 reps filtered] | **13.32ms** ±1% (range) |

_delivery p999 (lower is better)._

| params | maws-engine | fib | maws-conn | gorilla |
| --- | --- | --- | --- | --- |
| raw | **28.54ms** | 29.93ms ±3% (range) | **28.66ms** ±1% (range) | **28.27ms** [1/3 reps filtered] |
| deflate stdlib go1.27.4 level 1 threshold 1B window 15 no context takeover | **46.47ms** ±2% (range) | **45.88ms** ±3% (range) | **49.35ms** ±11% (range) ⚠noisy | **56.59ms** ±7% (range) ⚠noisy |

_allocs/delivery (lower is better)._

| params | maws-engine | fib | maws-conn | gorilla |
| --- | --- | --- | --- | --- |
| raw | **0.008507** ±1% (range) | 0.04345 ±2% (range) | **0.04092** | 0.2050 |
| deflate stdlib go1.27.4 level 1 threshold 1B window 15 no context takeover | **0.009020** | 0.1266 | **0.04143** | 0.7485 |

_B/delivery (lower is better)._

| params | maws-engine | fib | maws-conn | gorilla |
| --- | --- | --- | --- | --- |
| raw | **4.455 B** [1/3 reps filtered] | 13.53 B ±6% (range) ⚠noisy | **6.268 B** [1/3 reps filtered] | 62.39 B |
| deflate stdlib go1.27.4 level 1 threshold 1B window 15 no context takeover | 6.412 B ±2% (range) [1/3 reps filtered] ⚠noisy | 88.05 B ±24% (range) ⚠noisy | 10.46 B ±26% (range) ⚠noisy | 85.07 B ±3% (range) |

> Ranks delivery p99 at the same offered publish rate and subscriber population. In-window deliveries/s describes completed work during the publish window; deliveries completed during drain do not increase it. Complete delivery during drain alone does not establish sustainable throughput.

> Deflate figures measure the total configured WebSocket stack. Rows compare the same codec/version, level, window, context-takeover policy and client. The codec is the configured compressor. Thresholds 0B and 1B are equivalent for these nonempty payloads. The policy for sending incompressible messages raw and the inbound decoder remain library-specific and are disclosed below. Different codecs and archives with unavailable settings occupy separate rows.

> The reported compression ratio is logical payload bytes divided by observed WebSocket wire bytes, including frame headers; it is not a standalone codec ratio. See each adapter's server and client settings in the footnotes.

## Footnotes & disclosed asymmetries

- Callback-delivery libraries (maws-engine, maws-engine-klauspost, nbio, fib, gws) hand the server code a read buffer they reuse across messages, which favours them on server b/op and allocs/op. What a pull-based library costs there follows its read path rather than its group - a freshly allocated message per read, a caller-supplied buffer, or a stream copied through the library's own. Callback delivery is not how this report groups: gws hands messages to a callback but still blocks one goroutine per connection, so it ranks with the goroutine per conn peers.
- Latency ranks on client-observed application RTT p99, from WriteMessage start to ReadMessage return. It includes client framing, masking, socket writes, transport, server work and client reads/scheduling. End-to-end latency starts at the intended send-grid time. Send-grid lag is measured separately; more than 1% of scheduled sends over 50 ms late invalidates the generator. Incomplete schedules and invalid or duplicate echoes cannot supply ranked measurements.
- Broadcast parallel-8 application fan-out: the publisher's handler copies or prepares the message and returns after enqueuing it to workers that each write a disjoint subscriber group; after 16 queued publishes per worker the publisher blocks, which on an event loop (maws Engine, fib, nbio) blocks that loop inside its callback.
- fib - server: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec; client gorilla: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec
- gorilla - server: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec; client gorilla: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec
- fib prepared broadcast uses fib websocket.NewPreparedMessage + Connection.WritePreparedMessage (shared frame queue).
- gorilla prepared broadcast uses gorilla NewPreparedMessage + Conn.WritePreparedMessage.
- maws-conn - server: compress/flate go1.27.4, level 1, threshold 1B, window 15 bits, no context takeover, sends raw when compression is not smaller, inbound decoded by maws's built-in inflater; client gorilla: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec
- maws-engine - server: compress/flate go1.27.4, level 1, threshold 1B, window 15 bits, no context takeover, sends raw when compression is not smaller, inbound decoded by maws's built-in inflater; client gorilla: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec
- maws-conn prepared broadcast uses maws NewPreparedMessage + Conn.WritePreparedMessage.
- maws-engine prepared broadcast uses maws NewPreparedMessage + Conn.WritePreparedMessage.
- maws-engine uses http,2-reuseport,16-workers,disabled-spin.
