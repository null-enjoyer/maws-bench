# maws-bench report

[All reports and export notes](README.md) · [HTML](echo-direct.html) · [Data](data.zip)

| field | value |
|---|---|
| host | linux/amd64 (kernel 7.3.5) |
| os | NixOS 26.11 (Zokor) |
| go | go1.27.4 |
| preset | echo-direct |
| run settings | broadcast-fanout=serial, broadcast-method=write-message, broadcast-probes=0, churn-timing=ready-workers, echo-client=small-buffered, engine-acceptors=2, engine-admission=direct, engine-spin=disabled, engine-spin-budget=0, engine-workers=16, server-keepalive=disabled |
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
| generated | 2026-11-26T03:06:41Z |
| harness git sha | b8a2466c348c6da8719d872de4a2bf83bf1215ba |
| source github.com/null-enjoyer/maws | 1cc88c748cb0660be2fbcb5b1cda013cc61cacef (dirty), sha256 17e6e5629f7929ef06ab42b48168efe00d10e28ab0d545695d2ea6a9f237c2e5 |

## Preset

_The exact preset parameters this run was launched with (resolved from `presets.yml`)._

```yaml
echo-direct:
  base_epoll: maws-engine
  broadcast-fanout: serial
  broadcast-method: write-message
  broadcast-probes: "0"
  churn-timing: ready-workers
  duration: 20s
  echo-client: small-buffered
  engine-acceptors: "2"
  engine-admission: direct
  engine-spin: disabled
  engine-workers: "16"
  libs: [ maws-engine, fib ]
  reps: 3
  server-keepalive: disabled
  warmup: 3s
  workloads:
    echo:
      cells:
        - { connections: 30000, message-size: 64B }
        - { connections: 1, message-size: 1KiB }
        - { connections: 10000, message-size: 1KiB }
        - { connections: 5000, message-size: 16KiB }
        - { connections: 1000, message-size: 256KiB }
        - { connections: 100, message-size: 4MiB }
      compression: [ raw ]
      max-inflight-bytes: 6GiB
      payload: [ random ]
```

## Overview

The maws-bench harness measures 2 Go WebSocket libraries across 1 workload. The server and the load generator run as separate processes over loopback TCP; each cell is the median of repeated runs. When the load generator cannot sustain the offered rate the cell is load-limited and tagged accordingly (see the reading legend below).

Comparison groups:

- **event loop** (by concurrency model):
  - maws-engine (baseline)
  - fib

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

| workload | params | event loop |
| --- | --- | --- |
| Echo throughput | gorilla:small-buffered / 64B / 30000 conns | maws-engine +1% (fib) |
| Echo throughput | gorilla:small-buffered / 1KiB / 1 conns | maws-engine +42% (fib) |
| Echo throughput | gorilla:small-buffered / 1KiB / 10000 conns | maws-engine ~tie (fib) |
| Echo throughput | gorilla:baseline / 16KiB / 5000 conns | maws-engine +78% (fib) |
| Echo throughput | gorilla:baseline / 256KiB / 1000 conns | maws-engine +147% (fib) |
| Echo throughput | gorilla:baseline / 4MiB / 100 conns | maws-engine +70% (fib) |

## Echo throughput

_throughput MB/s (higher is better)._

- **event loop**:
  - maws-engine
  - fib
- **All cells**:
  - server keepalive disabled
  - random
  - raw

| params | maws-engine | fib |
| --- | --- | --- |
| gorilla:small-buffered / 64B / 30000 conns | **82.87 MB/s** | 82.13 MB/s [1/3 reps filtered] |
| gorilla:small-buffered / 1KiB / 1 conns | **157.7 MB/s** [1/3 reps filtered] | 111.1 MB/s |
| gorilla:small-buffered / 1KiB / 10000 conns | **1139.6 MB/s** | **1135.4 MB/s** ±2% (range) |
| gorilla:baseline / 16KiB / 5000 conns | **3587.6 MB/s** [1/3 reps filtered] | 2021.1 MB/s [1/3 reps filtered] |
| gorilla:baseline / 256KiB / 1000 conns | **5323.7 MB/s** [1/3 reps filtered] | 2156.7 MB/s [1/3 reps filtered] |
| gorilla:baseline / 4MiB / 100 conns | **3078.0 MB/s** | 1813.6 MB/s |

_round-trip (mean) (lower is better)._

| params | maws-engine | fib |
| --- | --- | --- |
| gorilla:small-buffered / 64B / 30000 conns | **23.17ms** | 23.38ms [1/3 reps filtered] |
| gorilla:small-buffered / 1KiB / 1 conns | **6.493µs** | 9.214µs |
| gorilla:small-buffered / 1KiB / 10000 conns | **8.985ms** | **9.019ms** ±2% (range) |
| gorilla:baseline / 16KiB / 5000 conns | **22.83ms** [1/3 reps filtered] | 40.53ms [1/3 reps filtered] |
| gorilla:baseline / 256KiB / 1000 conns | **49.24ms** [1/3 reps filtered] | 121.55ms [1/3 reps filtered] |
| gorilla:baseline / 4MiB / 100 conns | **136.27ms** | 231.27ms |

_server allocs/op (lower is better)._

| params | maws-engine | fib |
| --- | --- | --- |
| gorilla:small-buffered / 64B / 30000 conns | **0.00006341** [1/3 reps filtered] | 0.0001306 ±1% (range) |
| gorilla:small-buffered / 1KiB / 1 conns | **0.0002580** [1/3 reps filtered] | 0.0002859 ±4% (range) |
| gorilla:small-buffered / 1KiB / 10000 conns | **0.00007406** [1/3 reps filtered] | 0.0001422 ±4% (range) |
| gorilla:baseline / 16KiB / 5000 conns | **0.0003802** [1/3 reps filtered] | 4.152 |
| gorilla:baseline / 256KiB / 1000 conns | **0.004108** ±2% (range) | 15.71 [1/3 reps filtered] |
| gorilla:baseline / 4MiB / 100 conns | **0.1065** [1/3 reps filtered] | 29.92 |

_server B/op (lower is better)._

| params | maws-engine | fib |
| --- | --- | --- |
| gorilla:small-buffered / 64B / 30000 conns | **0.007106 B** [1/3 reps filtered] | 0.03991 B ±7% (range) ⚠noisy |
| gorilla:small-buffered / 1KiB / 1 conns | **0.04737 B** ±3% (range) | 0.08254 B ±52% (range) ⚠noisy |
| gorilla:small-buffered / 1KiB / 10000 conns | **0.008495 B** ±1% (range) | 0.03789 B ±24% (range) ⚠noisy |
| gorilla:baseline / 16KiB / 5000 conns | 0.1059 B ±18% (range) ⚠noisy | 30811 B [1/3 reps filtered] |
| gorilla:baseline / 256KiB / 1000 conns | 2.453 B ±39% (range) ⚠noisy | 1257239 B |
| gorilla:baseline / 4MiB / 100 conns | 4261 B ±60% (range) ⚠noisy | 24021576 B |

> Multiple benchmark methods are present. Compare the individual rows for each method.

## Footnotes & disclosed asymmetries

- Callback-delivery libraries (maws-engine, maws-engine-klauspost, nbio, fib, gws) hand the server code a read buffer they reuse across messages, which favours them on server b/op and allocs/op. What a pull-based library costs there follows its read path rather than its group - a freshly allocated message per read, a caller-supplied buffer, or a stream copied through the library's own. Callback delivery is not how this report groups: gws hands messages to a callback but still blocks one goroutine per connection, so it ranks with the goroutine per conn peers.
- Latency ranks on client-observed application RTT p99, from WriteMessage start to ReadMessage return. It includes client framing, masking, socket writes, transport, server work and client reads/scheduling. End-to-end latency starts at the intended send-grid time. Send-grid lag is measured separately; more than 1% of scheduled sends over 50 ms late invalidates the generator. Incomplete schedules and invalid or duplicate echoes cannot supply ranked measurements.
- Echo load method: gorilla:baseline.
- Echo load method: gorilla:small-buffered.
- maws-engine uses direct,2-reuseport,16-workers,disabled-spin.
