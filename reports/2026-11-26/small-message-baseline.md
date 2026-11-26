# maws-bench report

[All reports and export notes](README.md) · [HTML](small-message-baseline.html) · [Data](data.zip)

| field | value |
|---|---|
| host | linux/amd64 (kernel 7.3.5) |
| os | NixOS 26.11 (Zokor) |
| go | go1.27.4 |
| preset | small-message-baseline |
| run settings | broadcast-fanout=serial, broadcast-method=write-message, broadcast-probes=0, churn-timing=ready-workers, echo-client=baseline, engine-acceptors=default, engine-admission=http, engine-spin=disabled, engine-spin-budget=0, engine-workers=auto, server-keepalive=disabled |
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
| generated | 2026-11-26T02:28:09Z |
| harness git sha | b8a2466c348c6da8719d872de4a2bf83bf1215ba |
| source github.com/null-enjoyer/maws | 1cc88c748cb0660be2fbcb5b1cda013cc61cacef (dirty), sha256 17e6e5629f7929ef06ab42b48168efe00d10e28ab0d545695d2ea6a9f237c2e5 |

## Preset

_The exact preset parameters this run was launched with (resolved from `presets.yml`)._

```yaml
small-message-baseline:
  base_epoll: maws-engine
  base_gpc: maws-conn
  base_stream: maws-stream
  broadcast-fanout: serial
  broadcast-method: write-message
  broadcast-probes: "0"
  churn-timing: ready-workers
  duration: 15s
  echo-client: baseline
  engine-acceptors: default
  engine-admission: http
  engine-spin: disabled
  engine-workers: auto
  libs: [ maws-conn, maws-engine, maws-stream, gorilla, gorilla-stream, coder, coder-stream, gws, nbio, fib, gobwas ]
  reps: 3
  server-keepalive: disabled
  warmup: 3s
  workloads:
    echo:
      compression: [ raw ]
      connections: [ 10000 ]
      message-size: [ 64B, 1KiB ]
      payload: [ random ]
```

## Overview

The maws-bench harness measures 11 Go WebSocket libraries across 1 workload. The server and the load generator run as separate processes over loopback TCP; each cell is the median of repeated runs. When the load generator cannot sustain the offered rate the cell is load-limited and tagged accordingly (see the reading legend below).

Comparison groups:

- **event loop** (by concurrency model):
  - maws-engine (baseline)
  - nbio
  - fib
- **goroutine per conn** (by concurrency model):
  - maws-conn (baseline)
  - gorilla
  - coder
  - gws
  - gobwas
- **streaming API** (by API style):
  - maws-stream (baseline)
  - gorilla-stream
  - coder-stream

Workloads: Echo throughput.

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

- Echo throughput: throughput MB/s (higher is better)

| workload | params | event loop | goroutine per conn | streaming API |
| --- | --- | --- | --- | --- |
| Echo throughput | 64B | maws-engine ~tie (fib) | maws-conn -2% (gws) | maws-stream -0.3% (gorilla-stream) |
| Echo throughput | 1KiB | maws-engine +1% (fib) | maws-conn -3% (gws) | maws-stream ~tie (gorilla-stream) |

## Echo throughput

_throughput MB/s (higher is better)._

- **event loop**:
  - maws-engine
  - nbio
  - fib
- **goroutine per conn**:
  - maws-conn
  - gorilla
  - coder
  - gws
  - gobwas
- **streaming API**:
  - maws-stream
  - gorilla-stream
  - coder-stream
- **All cells**:
  - gorilla:baseline
  - server keepalive disabled
  - random
  - 10000 conns
  - raw

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 64B | **73.14 MB/s** | 66.96 MB/s | **73.93 MB/s** | 65.35 MB/s | 63.70 MB/s | 61.18 MB/s | **66.46 MB/s** | 58.07 MB/s | 64.73 MB/s | **64.93 MB/s** [1/3 reps filtered] | 17.92 MB/s |
| 1KiB | **774.5 MB/s** [1/3 reps filtered] | 725.2 MB/s [1/3 reps filtered] | 763.3 MB/s | 686.8 MB/s [1/3 reps filtered] | 656.9 MB/s | 627.0 MB/s | **708.7 MB/s** [1/3 reps filtered] | 621.1 MB/s | **689.1 MB/s** | **685.4 MB/s** | 263.2 MB/s |

_round-trip (mean) (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 64B | **8.750ms** | 9.558ms | **8.657ms** | 9.793ms | 10.05ms | 10.46ms | **9.629ms** | 11.02ms | 9.887ms | **9.857ms** [1/3 reps filtered] | 35.72ms |
| 1KiB | **13.22ms** [1/3 reps filtered] | 14.12ms [1/3 reps filtered] | 13.42ms | 14.91ms [1/3 reps filtered] | 15.59ms | 16.33ms | **14.45ms** [1/3 reps filtered] | 16.49ms | **14.86ms** | **14.94ms** | 38.90ms |

_server allocs/op (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 64B | **0.0001091** | 9.006 | 0.0001620 ±2% (range) | **0.00009043** [1/3 reps filtered] | 2.001 [1/3 reps filtered] | 1.001 [1/3 reps filtered] | 1.000 [1/3 reps filtered] | 2.000 | 2.000 | 2.000 | **1.010** |
| 1KiB | **0.0001653** | 9.008 [1/3 reps filtered] | 0.0002747 | **0.0001397** | 5.005 [1/3 reps filtered] | 4.005 | 1.001 [1/3 reps filtered] | 5.005 [1/3 reps filtered] | 2.000 [1/3 reps filtered] | 2.000 [1/3 reps filtered] | **1.016** |

_server B/op (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 64B | **0.01126 B** ±1% (range) | 181.3 B [1/3 reps filtered] | 0.04295 B ±26% (range) ⚠noisy | 0.01116 B [1/3 reps filtered] ⚠noisy | 520.1 B [1/3 reps filtered] | 512.1 B [1/3 reps filtered] | 16.03 B [1/3 reps filtered] | 528.0 B | **32.06 B** | 56.03 B [1/3 reps filtered] | 32769 B |
| 1KiB | **0.01733 B** | 183.3 B | 0.05650 B [1/3 reps filtered] ⚠noisy | **0.01895 B** ±3% (range) | 2185 B [1/3 reps filtered] | 2177 B | 16.39 B [1/3 reps filtered] | 2193 B [1/3 reps filtered] | **32.03 B** [1/3 reps filtered] | 56.03 B [1/3 reps filtered] | 32770 B |

## Footnotes & disclosed asymmetries

- Callback-delivery libraries (maws-engine, maws-engine-klauspost, nbio, fib, gws) hand the server code a read buffer they reuse across messages, which favours them on server b/op and allocs/op. What a pull-based library costs there follows its read path rather than its group - a freshly allocated message per read, a caller-supplied buffer, or a stream copied through the library's own. Callback delivery is not how this report groups: gws hands messages to a callback but still blocks one goroutine per connection, so it ranks with the goroutine per conn peers.
- Latency ranks on client-observed application RTT p99, from WriteMessage start to ReadMessage return. It includes client framing, masking, socket writes, transport, server work and client reads/scheduling. End-to-end latency starts at the intended send-grid time. Send-grid lag is measured separately; more than 1% of scheduled sends over 50 ms late invalidates the generator. Incomplete schedules and invalid or duplicate echoes cannot supply ranked measurements.
- Echo load method: gorilla:baseline.
- maws-engine uses http,1-listener,auto-workers,disabled-spin.
