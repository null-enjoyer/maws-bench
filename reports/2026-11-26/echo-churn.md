# maws-bench report

[All reports and export notes](README.md) · [HTML](echo-churn.html) · [Data](data.zip)

| field | value |
|---|---|
| host | linux/amd64 (kernel 7.3.5) |
| os | NixOS 26.11 (Zokor) |
| go | go1.27.4 |
| preset | echo-churn |
| run settings | broadcast-fanout=serial, broadcast-method=write-message, broadcast-probes=0, churn-timing=ready-workers, echo-client=small-buffered, engine-acceptors=default, engine-admission=http, engine-spin=disabled, engine-spin-budget=0, engine-workers=auto, server-keepalive=disabled |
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
| conntrack | 8 / 2000500 in use |
| conntrack timeouts | close 10s / time-wait 120s / fin-wait 120s |
| ephemeral ports | 1024-65535 |
| lib versions | coder v1.8.15, fib v1.8.0, gobwas v1.5.0, gorilla v1.5.3, gws v1.10.2, maws unreleased, nbio v1.7.2 |
| generated | 2026-11-26T01:00:55Z |
| harness git sha | b8a2466c348c6da8719d872de4a2bf83bf1215ba |
| source github.com/null-enjoyer/maws | 1cc88c748cb0660be2fbcb5b1cda013cc61cacef (dirty), sha256 17e6e5629f7929ef06ab42b48168efe00d10e28ab0d545695d2ea6a9f237c2e5 |

## Preset

_The exact preset parameters this run was launched with (resolved from `presets.yml`)._

```yaml
echo-churn:
  base_epoll: maws-engine
  base_gpc: maws-conn
  base_stream: maws-stream
  broadcast-fanout: serial
  broadcast-method: write-message
  broadcast-probes: "0"
  churn-timing: ready-workers
  duration: 3s
  echo-client: small-buffered
  engine-acceptors: default
  engine-admission: http
  engine-spin: disabled
  engine-workers: auto
  libs: [ maws-conn, maws-engine, maws-stream, gorilla, gorilla-stream, coder, coder-stream, gws, nbio, fib, gobwas ]
  reps: 3
  server-keepalive: disabled
  warmup: 1s
  workloads:
    churn:
      connections: [ 256, 1000, 10000 ]
    echo:
      compression: [ raw ]
      connections: [ 1, 1000 ]
      max-inflight-bytes: 6GiB
      message-size: [ 64B, 1KiB, 16KiB, 256KiB, 4MiB ]
      payload: [ random ]
```

## Overview

The maws-bench harness measures 11 Go WebSocket libraries across 2 workloads. The server and the load generator run as separate processes over loopback TCP; each cell is the median of repeated runs. When the load generator cannot sustain the offered rate the cell is load-limited and tagged accordingly (see the reading legend below).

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

Workloads: Echo throughput · Connection churn.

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
- Connection churn: cycles/s (higher is better)

| workload | params | event loop | goroutine per conn | streaming API |
| --- | --- | --- | --- | --- |
| Echo throughput | gorilla:small-buffered / 64B / 1 conns | maws-engine +38% (fib) | maws-conn ~tie (gws) | maws-stream ~tie (gorilla-stream) |
| Echo throughput | gorilla:small-buffered / 64B / 1000 conns | maws-engine +4% (fib) | maws-conn +0.4% (gws) | maws-stream +1% (gorilla-stream) |
| Echo throughput | gorilla:small-buffered / 1KiB / 1 conns | maws-engine +41% (fib) | maws-conn ~tie (gws) | maws-stream ~tie (gorilla-stream) |
| Echo throughput | gorilla:small-buffered / 1KiB / 1000 conns | maws-engine +4% (fib) | maws-conn ~tie (gws) | maws-stream ~tie (gorilla-stream) |
| Echo throughput | gorilla:baseline / 16KiB / 1 conns | maws-engine +16% (fib) | maws-conn +4% (gws) | maws-stream ~tie (gorilla-stream) |
| Echo throughput | gorilla:baseline / 16KiB / 1000 conns | maws-engine +2% (nbio) | maws-conn +23% (gws) | maws-stream +3% (gorilla-stream) |
| Echo throughput | gorilla:baseline / 256KiB / 1 conns | maws-engine +0.4% (nbio) | maws-conn +19% (gws) | maws-stream ~tie (gorilla-stream) |
| Echo throughput | gorilla:baseline / 256KiB / 1000 conns | maws-engine +24% (nbio) | maws-conn +62% (gobwas) | maws-stream ~tie (gorilla-stream) |
| Echo throughput | gorilla:baseline / 4MiB / 1 conns | maws-engine +9% (nbio) | maws-conn ~tie (gws) | maws-stream ~tie⚠ (coder-stream) |
| Echo throughput | gorilla:baseline / 4MiB / 1000 conns | maws-engine +41% (fib) | maws-conn +43%⚠ (gorilla) | maws-stream ~tie (gorilla-stream) |
| Connection churn | 256 conns | maws-engine -47% (fib) | maws-conn ~tie (gobwas) | maws-stream +3% (gorilla-stream) |
| Connection churn | 1000 conns | maws-engine -56% (fib) | maws-conn +1% (gobwas) | maws-stream +1% (gorilla-stream) |
| Connection churn | 10000 conns | maws-engine -30% (fib) | maws-conn ~tie (gobwas) | maws-stream ~tie (gorilla-stream) |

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
  - server keepalive disabled
  - random
  - raw

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gorilla:small-buffered / 64B / 1 conns | **9.641 MB/s** [1/3 reps filtered] | 6.604 MB/s [1/3 reps filtered] | 7.006 MB/s ±1% (range) | **10.51 MB/s** ±2% (range) | 9.956 MB/s ±2% (range) | 9.592 MB/s [1/3 reps filtered] | **10.42 MB/s** ±1% (range) | 7.236 MB/s | **10.47 MB/s** [1/3 reps filtered] | **10.44 MB/s** [1/3 reps filtered] | 6.198 MB/s ±4% (range) |
| gorilla:small-buffered / 64B / 1000 conns | **150.4 MB/s** | 103.6 MB/s [1/3 reps filtered] | 145.1 MB/s | **134.2 MB/s** [1/3 reps filtered] | 116.7 MB/s | 113.8 MB/s [1/3 reps filtered] | 133.8 MB/s [1/3 reps filtered] | 87.87 MB/s | **132.6 MB/s** [1/3 reps filtered] | 131.1 MB/s | 21.58 MB/s [1/3 reps filtered] |
| gorilla:small-buffered / 1KiB / 1 conns | **157.7 MB/s** | 100.8 MB/s ±2% (range) | 111.8 MB/s [1/3 reps filtered] | **167.3 MB/s** [1/3 reps filtered] | 146.8 MB/s [1/3 reps filtered] | 138.0 MB/s | **167.2 MB/s** | 131.2 MB/s | **165.9 MB/s** | **165.1 MB/s** | 99.84 MB/s |
| gorilla:small-buffered / 1KiB / 1000 conns | **2207.4 MB/s** | 1548.8 MB/s | 2130.8 MB/s | **1928.4 MB/s** | 1260.7 MB/s [1/3 reps filtered] | 1289.8 MB/s | **1943.8 MB/s** | 1074.4 MB/s | **1903.5 MB/s** [1/3 reps filtered] | **1891.8 MB/s** | 323.2 MB/s [1/3 reps filtered] |
| gorilla:baseline / 16KiB / 1 conns | **677.2 MB/s** [1/3 reps filtered] | 576.8 MB/s | 586.3 MB/s [1/3 reps filtered] | **667.3 MB/s** [1/3 reps filtered] | 594.1 MB/s | 584.8 MB/s | 644.5 MB/s [1/3 reps filtered] | 593.6 MB/s [1/3 reps filtered] | **651.0 MB/s** [1/3 reps filtered] | **646.4 MB/s** ±1% (range) | 526.4 MB/s ±4% (range) |
| gorilla:baseline / 16KiB / 1000 conns | **2890.9 MB/s** | 2824.6 MB/s | 2065.1 MB/s | **2850.1 MB/s** ±1% (range) | 1945.0 MB/s [1/3 reps filtered] | 2016.6 MB/s ±1% (range) | 2325.3 MB/s ±2% (range) | 1988.7 MB/s [1/3 reps filtered] | **2873.2 MB/s** ±1% (range) | 2801.8 MB/s [1/3 reps filtered] | 2176.8 MB/s |
| gorilla:baseline / 256KiB / 1 conns | **1030.4 MB/s** [1/3 reps filtered] | 1026.4 MB/s [1/3 reps filtered] | 802.7 MB/s ±2% (range) | **1050.1 MB/s** [1/3 reps filtered] | 879.9 MB/s ±2% (range) | 870.8 MB/s [1/3 reps filtered] | 885.7 MB/s [1/3 reps filtered] | 885.1 MB/s ±1% (range) | **952.3 MB/s** [1/3 reps filtered] | **960.5 MB/s** [1/3 reps filtered] | 951.4 MB/s |
| gorilla:baseline / 256KiB / 1000 conns | **5220.4 MB/s** [1/3 reps filtered] | 4211.3 MB/s | 2120.0 MB/s | **4668.8 MB/s** | 2868.0 MB/s | 2790.9 MB/s [1/3 reps filtered] | 2824.8 MB/s [1/3 reps filtered] | 2880.8 MB/s | **5042.5 MB/s** [1/3 reps filtered] | **5135.8 MB/s** [1/3 reps filtered] | 4754.9 MB/s |
| gorilla:baseline / 4MiB / 1 conns | **1208.7 MB/s** [1/3 reps filtered] | 1107.3 MB/s ±2% (range) | 974.5 MB/s [1/3 reps filtered] | **1245.7 MB/s** ±3% (range) | 1097.5 MB/s ±5% (range) ⚠noisy | **1126.9 MB/s** ±8% (range) ⚠noisy | **1178.6 MB/s** ±4% (range) | **1135.3 MB/s** ±9% (range) ⚠noisy | **1077.2 MB/s** [1/3 reps filtered] | **1090.5 MB/s** ±3% (range) | **1103.1 MB/s** ±6% (range) ⚠noisy |
| gorilla:baseline / 4MiB / 1000 conns | **2211.8 MB/s** | 1451.2 MB/s ±3% (range) | 1564.5 MB/s | **2580.9 MB/s** | 1800.8 MB/s ±7% (range) ⚠noisy | 1781.2 MB/s ±4% (range) | 1452.6 MB/s [1/3 reps filtered] ⚠noisy | 1705.7 MB/s ±1% (range) [1/3 reps filtered] ⚠noisy | **3390.4 MB/s** ±1% (range) | **3391.8 MB/s** | 3328.2 MB/s [1/3 reps filtered] |

_round-trip (mean) (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gorilla:small-buffered / 64B / 1 conns | **6.638µs** [1/3 reps filtered] | 9.690µs [1/3 reps filtered] | 9.134µs ±1% (range) | **6.092µs** ±2% (range) | 6.428µs ±2% (range) | 6.671µs | **6.140µs** ±1% (range) | 8.844µs | **6.112µs** [1/3 reps filtered] | **6.132µs** [1/3 reps filtered] | 10.32µs ±4% (range) |
| gorilla:small-buffered / 64B / 1000 conns | **425.7µs** | 617.5µs [1/3 reps filtered] | 440.9µs | **476.7µs** [1/3 reps filtered] | 548.6µs | 562.6µs [1/3 reps filtered] | 478.5µs [1/3 reps filtered] | 728.3µs | **482.5µs** [1/3 reps filtered] | 488.2µs | 2.965ms [1/3 reps filtered] |
| gorilla:small-buffered / 1KiB / 1 conns | **6.491µs** | 10.16µs ±2% (range) | 9.162µs [1/3 reps filtered] | **6.120µs** [1/3 reps filtered] | 6.973µs [1/3 reps filtered] | 7.420µs | **6.125µs** | 7.803µs | **6.173µs** | **6.201µs** | 10.26µs |
| gorilla:small-buffered / 1KiB / 1000 conns | **463.9µs** | 661.2µs | 480.6µs | **531.0µs** | 812.2µs [1/3 reps filtered] | 793.9µs | **526.8µs** | 953.1µs | **538.0µs** [1/3 reps filtered] | **541.3µs** | 3.168ms [1/3 reps filtered] |
| gorilla:baseline / 16KiB / 1 conns | **24.19µs** [1/3 reps filtered] | 28.40µs | 27.94µs [1/3 reps filtered] | **24.55µs** [1/3 reps filtered] | 27.58µs | 28.01µs | 25.42µs [1/3 reps filtered] | 27.60µs [1/3 reps filtered] | **25.17µs** [1/3 reps filtered] | **25.35µs** ±1% (range) | 31.12µs ±4% (range) |
| gorilla:baseline / 16KiB / 1000 conns | **5.667ms** | 5.801ms | 7.934ms | **5.749ms** ±1% (range) | 8.424ms [1/3 reps filtered] | 8.124ms ±1% (range) | 7.046ms ±2% (range) | 8.239ms [1/3 reps filtered] | **5.702ms** ±1% (range) | 5.848ms [1/3 reps filtered] | 7.527ms |
| gorilla:baseline / 256KiB / 1 conns | **254.4µs** [1/3 reps filtered] | 255.4µs [1/3 reps filtered] | 326.6µs ±2% (range) | **249.6µs** [1/3 reps filtered] | 297.9µs ±2% (range) | 301.0µs [1/3 reps filtered] | 296.0µs [1/3 reps filtered] | 296.2µs ±1% (range) | **275.3µs** [1/3 reps filtered] | **272.9µs** [1/3 reps filtered] | 275.5µs |
| gorilla:baseline / 256KiB / 1000 conns | **50.22ms** [1/3 reps filtered] | 62.25ms | 123.66ms | **56.15ms** | 91.40ms | 93.93ms [1/3 reps filtered] | 92.80ms [1/3 reps filtered] | 91.00ms | **51.99ms** [1/3 reps filtered] | **51.04ms** [1/3 reps filtered] | 55.13ms |
| gorilla:baseline / 4MiB / 1 conns | **3.470ms** [1/3 reps filtered] | 3.788ms ±2% (range) | 4.304ms [1/3 reps filtered] | **3.367ms** ±3% (range) | 3.822ms ±5% (range) ⚠noisy | **3.722ms** ±8% (range) ⚠noisy | **3.559ms** ±4% (range) | **3.695ms** ±9% (range) ⚠noisy | **3.894ms** [1/3 reps filtered] | **3.846ms** ±3% (range) | **3.762ms** ±1% (range) [1/3 reps filtered] ⚠noisy |
| gorilla:baseline / 4MiB / 1000 conns | **1896.33ms** | 2890.17ms ±3% (range) | 2680.97ms | **1625.14ms** | 2329.19ms ±7% (range) ⚠noisy | 2354.79ms ±3% (range) | 2887.40ms [1/3 reps filtered] ⚠noisy | 2459.39ms ±1% (range) [1/3 reps filtered] ⚠noisy | **1237.11ms** ±1% (range) | **1236.60ms** | 1260.24ms [1/3 reps filtered] |

_server allocs/op (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gorilla:small-buffered / 64B / 1 conns | 0.002282 [1/3 reps filtered] | 9.003 [1/3 reps filtered] | **≈0** [1/3 reps filtered] | **≈0** | 2.002 [1/3 reps filtered] | 1.002 | 1.001 | 2.002 | 2.001 [1/3 reps filtered] | 2.001 [1/3 reps filtered] | **1.034** |
| gorilla:small-buffered / 64B / 1000 conns | **0.0002676** | 9.005 | 0.0003140 ±4% (range) | **0.0002222** [1/3 reps filtered] | 2.004 [1/3 reps filtered] | 1.003 | 1.001 | 2.005 [1/3 reps filtered] | 2.000 | 2.001 | **1.018** |
| gorilla:small-buffered / 1KiB / 1 conns | 0.002240 [1/3 reps filtered] | 9.003 | **≈0** | **≈0** | 5.004 | 4.004 | 1.001 | 5.004 [1/3 reps filtered] | 2.001 | 2.001 | **1.033** |
| gorilla:small-buffered / 1KiB / 1000 conns | **0.0002880** [1/3 reps filtered] | 9.005 | 0.0003313 ±2% (range) | **0.0002480** ±1% (range) | 5.007 | 4.006 [1/3 reps filtered] | 1.001 [1/3 reps filtered] | 5.009 | 2.001 | 2.001 | **1.015** |
| gorilla:baseline / 16KiB / 1 conns | **0.008425** | 11.99 [1/3 reps filtered] | 4.255 | **≈0** [1/3 reps filtered] | 16.06 [1/3 reps filtered] | 13.05 | 5.185 | 14.05 [1/3 reps filtered] | 2.004 | 2.004 | **1.043** |
| gorilla:baseline / 16KiB / 1000 conns | **0.003521** ±1% (range) | 9.456 | 4.273 | **0.002711** [1/3 reps filtered] | 16.02 | 13.01 [1/3 reps filtered] | 5.185 | 14.02 | 2.003 [1/3 reps filtered] | 2.003 | **1.010** |
| gorilla:baseline / 256KiB / 1 conns | **0.08679** [1/3 reps filtered] | 81.65 [1/3 reps filtered] | 19.51 | **≈0** [1/3 reps filtered] | 23.73 | 20.70 [1/3 reps filtered] | 13.17 | 21.71 | 2.045 | 2.044 | **1.088** |
| gorilla:baseline / 256KiB / 1000 conns | **0.03227** [1/3 reps filtered] | 27.61 [1/3 reps filtered] | 15.92 [1/3 reps filtered] | **0.02607** ±2% (range) | 23.09 | 20.09 [1/3 reps filtered] | 12.08 [1/3 reps filtered] | 21.08 | 2.027 [1/3 reps filtered] | 2.024 | **1.033** |
| gorilla:baseline / 4MiB / 1 conns | **1.195** [1/3 reps filtered] | 1264.1 | 44.91 | **≈0** | 34.67 [1/3 reps filtered] | 31.68 | 21.88 [1/3 reps filtered] | 32.69 | 2.632 | 2.617 | **1.676** [1/3 reps filtered] |
| gorilla:baseline / 4MiB / 1000 conns | **1.186** [1/3 reps filtered] | 345.0 ±1% (range) | 30.34 | **0.5602** ±1% (range) | 31.71 | 28.76 | 17.14 | 29.75 [1/3 reps filtered] | 2.717 [1/3 reps filtered] | 2.414 | **1.478** ±2% (range) |

_server B/op (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| gorilla:small-buffered / 64B / 1 conns | **0.3283 B** [1/3 reps filtered] | 177.0 B | 0.5419 B [1/3 reps filtered] ⚠noisy | **0.2525 B** ±2% (range) | 520.3 B | 512.3 B | 16.38 B | 528.4 B | **34.25 B** | 56.32 B | 32769 B |
| gorilla:small-buffered / 64B / 1000 conns | **0.02773 B** ±4% (range) | 179.7 B | 0.1111 B ±17% (range) ⚠noisy | 0.02793 B ±6% (range) ⚠noisy | 520.4 B [1/3 reps filtered] | 512.3 B | 16.09 B | 528.6 B [1/3 reps filtered] | **32.17 B** | 56.08 B | 32770 B |
| gorilla:small-buffered / 1KiB / 1 conns | 0.3341 B [1/3 reps filtered] ⚠noisy | 177.3 B [1/3 reps filtered] | 0.5363 B ±28% (range) ⚠noisy | **0.2522 B** | 2184 B [1/3 reps filtered] | 2176 B [1/3 reps filtered] | 16.42 B | 2192 B | **34.38 B** | 56.32 B | 32769 B |
| gorilla:small-buffered / 1KiB / 1000 conns | 0.02887 B [1/3 reps filtered] ⚠noisy | 180.1 B | 0.1046 B ±6% (range) ⚠noisy | 0.03093 B ±2% (range) [1/3 reps filtered] ⚠noisy | 2185 B | 2177 B | 16.24 B | 2193 B | **32.10 B** [1/3 reps filtered] | 56.08 B [1/3 reps filtered] | 32770 B |
| gorilla:baseline / 16KiB / 1 conns | 2.016 B ±14% (range) ⚠noisy | 254.3 B | 32150 B [1/3 reps filtered] | **1.266 B** [1/3 reps filtered] | 37842 B | 37762 B | 29419 B [1/3 reps filtered] | 37778 B [1/3 reps filtered] | **35.01 B** [1/3 reps filtered] | 57.27 B | 32770 B |
| gorilla:baseline / 16KiB / 1000 conns | 0.4136 B [1/3 reps filtered] ⚠noisy | 198.7 B [1/3 reps filtered] | 31487 B | **0.3567 B** ±5% (range) | 37842 B | 37761 B [1/3 reps filtered] | 28929 B [1/3 reps filtered] | 37778 B | **32.67 B** | 56.36 B | 32769 B |
| gorilla:baseline / 256KiB / 1 conns | **12.77 B** [1/3 reps filtered] | 2028 B ±6% (range) ⚠noisy | 1288928 B | **10.14 B** [1/3 reps filtered] | 629742 B [1/3 reps filtered] | 629661 B | 794544 B | 629677 B [1/3 reps filtered] | **46.40 B** [1/3 reps filtered] | 67.07 B | 32783 B |
| gorilla:baseline / 256KiB / 1000 conns | 163.4 B ±2% (range) [1/3 reps filtered] ⚠noisy | 594.2 B ±6% (range) [1/3 reps filtered] ⚠noisy | 1261066 B [1/3 reps filtered] | 3.752 B ±14% (range) ⚠noisy | 629722 B | 629642 B [1/3 reps filtered] | 791885 B | 629657 B [1/3 reps filtered] | 35.88 B ±3% (range) [1/3 reps filtered] ⚠noisy | 59.88 B ±2% (range) | 32773 B [1/3 reps filtered] |
| gorilla:baseline / 4MiB / 1 conns | **180.2 B** [1/3 reps filtered] | 81815 B ±81% (range) ⚠noisy | 21403312 B | **141.7 B** ±4% (range) | 9994308 B | 9994225 B | 12597464 B | 9994252 B [1/3 reps filtered] | **233.9 B** [1/3 reps filtered] ⚠noisy | **210.9 B** ±2% (range) | 32953 B [1/3 reps filtered] |
| gorilla:baseline / 4MiB / 1000 conns | 866316 B [1/3 reps filtered] ⚠noisy | 19916244 B [1/3 reps filtered] | 22515863 B | 123.0 B [1/3 reps filtered] ⚠noisy | 9994162 B [1/3 reps filtered] | 9994094 B [1/3 reps filtered] | 12590200 B [1/3 reps filtered] | 9994104 B | 4076 B ±4% (range) [1/3 reps filtered] ⚠noisy | 113.5 B ±11% (range) ⚠noisy | 32832 B |

> Multiple benchmark methods are present. Compare the individual rows for each method.

## Connection churn

_cycles/s (higher is better)._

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
  - ready-workers v1
  - gorilla
  - warmup 0s/window 3s
  - server keepalive disabled
  - random
  - 256B
  - raw

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 256 conns | 157.6k/s ±1% (range) | 123.0k/s [1/3 reps filtered] | **231.7k/s** | **101.4k/s** [1/3 reps filtered] | 98.60k/s [1/3 reps filtered] | 79.92k/s [1/3 reps filtered] | 92.59k/s | **99.75k/s** | **103.8k/s** [1/3 reps filtered] | 100.4k/s [1/3 reps filtered] | 44.62k/s ±1% (range) |
| 1000 conns | 154.7k/s [1/3 reps filtered] | 120.4k/s [1/3 reps filtered] | **241.9k/s** | **98.64k/s** [1/3 reps filtered] | 96.40k/s [1/3 reps filtered] | 78.61k/s | 89.86k/s [1/3 reps filtered] | 97.19k/s [1/3 reps filtered] | **100.3k/s** | 98.94k/s [1/3 reps filtered] | 44.51k/s ±2% (range) |
| 10000 conns | 144.8k/s | 117.1k/s | **188.8k/s** ±1% (range) | **108.2k/s** [1/3 reps filtered] | **105.8k/s** ±3% (range) | 95.24k/s ±3% (range) | 101.4k/s ±3% (range) | **106.6k/s** ±3% (range) | **105.6k/s** ±2% (range) | **105.9k/s** ±1% (range) | 73.47k/s ±9% (range) ⚠noisy |

_cycle p50 (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 256 conns | 1.516ms | 2.029ms [1/3 reps filtered] | **876.5µs** | **2.466ms** | 2.521ms | 2.998ms ±1% (range) | 2.703ms | 2.501ms | **2.408ms** | 2.484ms | 5.603ms ±2% (range) |
| 1000 conns | 6.283ms | 8.114ms | **3.670ms** | **9.904ms** | 10.17ms | 12.44ms | 10.88ms [1/3 reps filtered] | 10.02ms | **9.740ms** | 9.921ms | 22.27ms ±1% (range) |
| 10000 conns | 67.90ms | 85.33ms | **51.33ms** [1/3 reps filtered] | **92.34ms** | **94.24ms** ±3% (range) | 105.12ms ±3% (range) | 98.50ms ±3% (range) | **93.78ms** ±3% (range) | **93.85ms** ±2% (range) | **93.26ms** [1/3 reps filtered] | 137.63ms ±9% (range) ⚠noisy |

_cycle p99 (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 256 conns | 4.047ms ±1% (range) | **2.918ms** | 4.272ms ±1% (range) | **3.695ms** ±3% (range) | 3.987ms | 5.362ms | 4.211ms ±1% (range) | **3.848ms** ±3% (range) | **3.619ms** ±2% (range) | 3.729ms | 9.535ms ±1% (range) |
| 1000 conns | **8.446ms** ±2% (range) | 9.290ms ±1% (range) | 12.66ms ±3% (range) | **12.03ms** | 12.42ms [1/3 reps filtered] | 17.35ms ±4% (range) | 13.79ms | 12.48ms ±2% (range) | **11.71ms** ±1% (range) | 11.93ms [1/3 reps filtered] | 27.64ms ±5% (range) |
| 10000 conns | **127.96ms** ±2% (range) [1/3 reps filtered] ⚠noisy | **101.32ms** ±13% (range) ⚠noisy | **87.56ms** ±6% (range) ⚠noisy | **105.51ms** ±7% (range) ⚠noisy | **121.37ms** ±10% (range) ⚠noisy | **117.57ms** ±6% (range) ⚠noisy | **112.39ms** ±16% (range) ⚠noisy | **115.54ms** ±7% (range) ⚠noisy | **105.84ms** ±4% (range) | **107.09ms** [1/3 reps filtered] | 160.83ms ±1% (range) [1/3 reps filtered] ⚠noisy |

_allocs/op (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | gws | gobwas | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 256 conns | 54.05 | 75.48 | **21.19** | **50.58** | 57.47 [1/3 reps filtered] | 109.9 | 78.97 | 53.47 [1/3 reps filtered] | **52.61** | 57.45 | 111.9 |
| 1000 conns | 54.04 | 75.50 | **21.13** | **50.60** | 57.48 [1/3 reps filtered] | 110.0 [1/3 reps filtered] | 79.02 | 53.46 [1/3 reps filtered] | **52.63** | 57.47 | 111.9 [1/3 reps filtered] |
| 10000 conns | 54.05 | 75.51 [1/3 reps filtered] | **21.09** | **50.29** [1/3 reps filtered] | 57.29 [1/3 reps filtered] | 108.8 [1/3 reps filtered] | 78.16 | 53.27 | **52.32** | 57.28 [1/3 reps filtered] | 109.5 |

> A cycle includes connect, upgrade, echo and local close.

## Footnotes & disclosed asymmetries

- Callback-delivery libraries (maws-engine, maws-engine-klauspost, nbio, fib, gws) hand the server code a read buffer they reuse across messages, which favours them on server b/op and allocs/op. What a pull-based library costs there follows its read path rather than its group - a freshly allocated message per read, a caller-supplied buffer, or a stream copied through the library's own. Callback delivery is not how this report groups: gws hands messages to a callback but still blocks one goroutine per connection, so it ranks with the goroutine per conn peers.
- Latency ranks on client-observed application RTT p99, from WriteMessage start to ReadMessage return. It includes client framing, masking, socket writes, transport, server work and client reads/scheduling. End-to-end latency starts at the intended send-grid time. Send-grid lag is measured separately; more than 1% of scheduled sends over 50 ms late invalidates the generator. Incomplete schedules and invalid or duplicate echoes cannot supply ranked measurements.
- Churn method: ready-workers v1, gorilla, warmup 0s/window 3s. Ops, rate and latency include all successful cycles admitted in the window, including drain; rate divides by configured admission duration. Probe is binary ping (4 bytes), independent of size metadata; source rotation uses 17 loopback IPs. Workers and histograms are ready before release; warmup is quiescent before measurement. Allocation snapshots and acknowledged diagnostic CPU boundaries enclose release through drain; denominators are the same successful-cycle cohort (failed attempts also consume resources). measure_end follows drain; admission_end_ns is the admission deadline. Snapshot/RPC and diagnostic overhead remain included; resource cost is not isolated successful-operation cost.
- Echo load method: gorilla:baseline.
- Echo load method: gorilla:small-buffered.
- maws-engine uses http,1-listener,auto-workers,disabled-spin.
