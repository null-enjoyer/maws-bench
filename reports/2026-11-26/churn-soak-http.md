# maws-bench report

[All reports and export notes](README.md) · [HTML](churn-soak-http.html) · [Data](data.zip)

| field | value |
|---|---|
| host | linux/amd64 (kernel 7.3.5) |
| os | NixOS 26.11 (Zokor) |
| go | go1.27.4 |
| preset | churn-soak-http |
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
| generated | 2026-11-26T04:24:16Z |
| harness git sha | b8a2466c348c6da8719d872de4a2bf83bf1215ba |
| source github.com/null-enjoyer/maws | 1cc88c748cb0660be2fbcb5b1cda013cc61cacef (dirty), sha256 17e6e5629f7929ef06ab42b48168efe00d10e28ab0d545695d2ea6a9f237c2e5 |

## Preset

_The exact preset parameters this run was launched with (resolved from `presets.yml`)._

```yaml
churn-soak-http:
  base_epoll: maws-engine
  base_gpc: maws-conn
  broadcast-fanout: serial
  broadcast-method: write-message
  broadcast-probes: "0"
  churn-timing: ready-workers
  duration: 600s
  echo-client: baseline
  engine-acceptors: default
  engine-admission: http
  engine-spin: disabled
  engine-workers: auto
  libs: [ maws-conn, maws-engine ]
  reps: 1
  server-keepalive: disabled
  warmup: 0s
  workloads:
    churn:
      connections: [ 10000 ]
```

## Overview

The maws-bench harness measures 2 Go WebSocket libraries across 1 workload. The server and the load generator run as separate processes over loopback TCP; each cell is the median of repeated runs. When the load generator cannot sustain the offered rate the cell is load-limited and tagged accordingly (see the reading legend below).

Comparison groups:

- **event loop** (by concurrency model):
  - maws-engine (baseline)
- **goroutine per conn** (by concurrency model):
  - maws-conn (baseline)

Workloads: Connection churn.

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

- Connection churn: cycles/s (higher is better)

| workload | params | event loop | goroutine per conn |
| --- | --- | --- | --- |
| Connection churn | random / 256B | maws-engine | maws-conn |

## Connection churn

_cycles/s (higher is better)._

- **event loop**:
  - maws-engine
- **goroutine per conn**:
  - maws-conn

| params | maws-engine | maws-conn |
| --- | --- | --- |
| random / 256B | **143.0k/s** | **104.6k/s** |

_cycle p50 (lower is better)._

| params | maws-engine | maws-conn |
| --- | --- | --- |
| random / 256B | **69.86ms** | **95.09ms** |

_cycle p99 (lower is better)._

| params | maws-engine | maws-conn |
| --- | --- | --- |
| random / 256B | **73.99ms** | **104.20ms** |

_allocs/op (lower is better)._

| params | maws-engine | maws-conn |
| --- | --- | --- |
| random / 256B | **54.02** | **50.29** |

> A cycle includes connect, upgrade, echo and local close.

## Footnotes & disclosed asymmetries

- Callback-delivery libraries (maws-engine, maws-engine-klauspost, nbio, fib, gws) hand the server code a read buffer they reuse across messages, which favours them on server b/op and allocs/op. What a pull-based library costs there follows its read path rather than its group - a freshly allocated message per read, a caller-supplied buffer, or a stream copied through the library's own. Callback delivery is not how this report groups: gws hands messages to a callback but still blocks one goroutine per connection, so it ranks with the goroutine per conn peers.
- Latency ranks on client-observed application RTT p99, from WriteMessage start to ReadMessage return. It includes client framing, masking, socket writes, transport, server work and client reads/scheduling. End-to-end latency starts at the intended send-grid time. Send-grid lag is measured separately; more than 1% of scheduled sends over 50 ms late invalidates the generator. Incomplete schedules and invalid or duplicate echoes cannot supply ranked measurements.
- Churn method: ready-workers v1, gorilla, warmup 0s/window 10m0s. Ops, rate and latency include all successful cycles admitted in the window, including drain; rate divides by configured admission duration. Probe is binary ping (4 bytes), independent of size metadata; source rotation uses 17 loopback IPs. Workers and histograms are ready before release; warmup is quiescent before measurement. Allocation snapshots and acknowledged diagnostic CPU boundaries enclose release through drain; denominators are the same successful-cycle cohort (failed attempts also consume resources). measure_end follows drain; admission_end_ns is the admission deadline. Snapshot/RPC and diagnostic overhead remain included; resource cost is not isolated successful-operation cost.
- maws-engine uses http,1-listener,auto-workers,disabled-spin.
