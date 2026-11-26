# maws-bench report

[All reports and export notes](README.md) · [HTML](headline.html) · [Data](data.zip)

| field | value |
|---|---|
| host | linux/amd64 (kernel 7.3.5) |
| os | NixOS 26.11 (Zokor) |
| go | go1.27.4 |
| preset | headline |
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
| conntrack | 21 / 2000500 in use |
| conntrack timeouts | close 10s / time-wait 120s / fin-wait 120s |
| ephemeral ports | 1024-65535 |
| lib versions | coder v1.8.15, fib v1.8.0, gobwas v1.5.0, gorilla v1.5.3, gws v1.10.2, maws unreleased, nbio v1.7.2 |
| generated | 2026-11-25T21:33:01Z |
| harness git sha | b8a2466c348c6da8719d872de4a2bf83bf1215ba |
| source github.com/null-enjoyer/maws | 1cc88c748cb0660be2fbcb5b1cda013cc61cacef (dirty), sha256 17e6e5629f7929ef06ab42b48168efe00d10e28ab0d545695d2ea6a9f237c2e5 |

## Preset

_The exact preset parameters this run was launched with (resolved from `presets.yml`)._

```yaml
headline:
  base_epoll: maws-engine
  base_gpc: maws-conn
  broadcast-fanout: serial
  broadcast-method: write-message
  broadcast-probes: "0"
  churn-timing: ready-workers
  duration: 30s
  echo-client: small-buffered
  engine-acceptors: default
  engine-admission: http
  engine-spin: disabled
  engine-workers: auto
  libs: [ maws-engine, maws-conn, nbio, fib, gws, gorilla ]
  reps: 3
  server-keepalive: disabled
  warmup: 3s
  workloads:
    broadcast:
      cells:
        - { connections: 10000, message-size: 1KiB, rate: 10 }
        - { connections: 50000, message-size: 256B, rate: 1 }
        - { connections: 50000, message-size: 16KiB, rate: 1 }
      compression: [ raw ]
      payload: [ random ]
    echo:
      cells:
        - { connections: 30000, message-size: 64B }
        - { connections: 10000, message-size: 1KiB }
        - { connections: 5000, message-size: 16KiB }
        - { connections: 1000, message-size: 256KiB }
        - { connections: 100, message-size: 4MiB }
        - { connections: 1, message-size: 1KiB }
      compression: [ raw ]
      max-inflight-bytes: 6GiB
      payload: [ random ]
    idle:
      cells:
        - { connections: 250000 }
      duration: 180s
      reps: 1
    latency:
      cells:
        - { connections: 100, message-size: 1KiB, rate: 50000 }
        - { connections: 1000, message-size: 1KiB, rate: 50000 }
        - { connections: 10000, message-size: 1KiB, rate: 50000 }
        - { connections: 10000, message-size: 32KiB, rate: 25000 }
        - { connections: 10000, message-size: 64KiB, rate: 12500 }
      compression: [ raw ]
      duration: 60s
      pacing: spread
      payload: [ random ]
```

## Overview

The maws-bench harness measures 6 Go WebSocket libraries across 4 workloads. The server and the load generator run as separate processes over loopback TCP; each cell is the median of repeated runs. When the load generator cannot sustain the offered rate the cell is load-limited and tagged accordingly (see the reading legend below).

Comparison groups:

- **event loop** (by concurrency model):
  - maws-engine (baseline)
  - nbio
  - fib
- **goroutine per conn** (by concurrency model):
  - maws-conn (baseline)
  - gorilla
  - gws

Workloads: Echo throughput · Broadcast fan-out · Latency under load · Idle connection memory.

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
- Broadcast fan-out: delivery p99 at offered publish rate (lower is better)
- Latency under load: client-observed application RTT p99 (actual-send→receive) (lower is better)
- Idle connection memory: bytes/conn (lower is better)

| workload | params | event loop | goroutine per conn |
| --- | --- | --- | --- |
| Echo throughput | gorilla:small-buffered / 64B / 30000 conns | maws-engine ~tie (fib) | maws-conn -2% (gws) |
| Echo throughput | gorilla:small-buffered / 1KiB / 1 conns | maws-engine +43% (fib) | maws-conn ~tie (gws) |
| Echo throughput | gorilla:small-buffered / 1KiB / 10000 conns | maws-engine ~tie (fib) | maws-conn -5% (gws) |
| Echo throughput | gorilla:baseline / 16KiB / 5000 conns | maws-engine +15% (nbio) | maws-conn +32% (gws) |
| Echo throughput | gorilla:baseline / 256KiB / 1000 conns | maws-engine +22% (nbio) | maws-conn +66% (gws) |
| Echo throughput | gorilla:baseline / 4MiB / 100 conns | maws-engine -1% (nbio) | maws-conn +40% (gorilla) |
| Broadcast fan-out | 256B / 50000 conns / 1/s | maws-engine -2% (fib) | maws-conn -0.4% (gws) |
| Broadcast fan-out | 1KiB / 10000 conns / 10/s | maws-engine -2% (fib) | maws-conn ~tie (gws) |
| Broadcast fan-out | 16KiB / 50000 conns / 1/s | maws-engine -3% (fib) | maws-conn ~tie (gws) |
| Latency under load | 1KiB / 100 conns / 50000/s | maws-engine +49% (fib) | maws-conn ~tie (gws) |
| Latency under load | 1KiB / 1000 conns / 50000/s | maws-engine +45% (fib) | maws-conn ~tie (gws) |
| Latency under load | 1KiB / 10000 conns / 50000/s | maws-engine +27% (nbio) | maws-conn -4% (gws) |
| Latency under load | 32KiB / 10000 conns / 25000/s | maws-engine +10% (nbio) | maws-conn +16% (gws) |
| Latency under load | 64KiB / 10000 conns / 12500/s | maws-engine +5% (nbio) | maws-conn +26% (gws) |
| Idle connection memory | random / 0B | maws-engine +21% (fib) | maws-conn +0.0% (gws) |

## Echo throughput

_throughput MB/s (higher is better)._

- **event loop**:
  - maws-engine
  - nbio
  - fib
- **goroutine per conn**:
  - maws-conn
  - gorilla
  - gws
- **All cells**:
  - server keepalive disabled
  - random
  - raw

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| gorilla:small-buffered / 64B / 30000 conns | **82.19 MB/s** | 73.85 MB/s | **81.95 MB/s** | 71.74 MB/s [1/3 reps filtered] | 68.77 MB/s [1/3 reps filtered] | **73.05 MB/s** |
| gorilla:small-buffered / 1KiB / 1 conns | **158.4 MB/s** [1/3 reps filtered] | 103.7 MB/s [1/3 reps filtered] | 110.5 MB/s | **167.5 MB/s** | 147.2 MB/s | **166.8 MB/s** [1/3 reps filtered] |
| gorilla:small-buffered / 1KiB / 10000 conns | **1113.2 MB/s** [1/3 reps filtered] | 998.5 MB/s | **1144.1 MB/s** ±2% (range) | 935.0 MB/s [1/3 reps filtered] | 800.2 MB/s [1/3 reps filtered] | **980.7 MB/s** |
| gorilla:baseline / 16KiB / 5000 conns | **3587.7 MB/s** [1/3 reps filtered] | 3126.5 MB/s ±2% (range) | 2011.2 MB/s [1/3 reps filtered] | **3198.8 MB/s** [1/3 reps filtered] | 1926.7 MB/s [1/3 reps filtered] | 2421.5 MB/s |
| gorilla:baseline / 256KiB / 1000 conns | **5265.9 MB/s** [1/3 reps filtered] | 4318.1 MB/s | 2158.3 MB/s [1/3 reps filtered] | **4765.2 MB/s** | 2848.4 MB/s ±1% (range) | 2878.6 MB/s [1/3 reps filtered] |
| gorilla:baseline / 4MiB / 100 conns | 3149.4 MB/s | **3184.3 MB/s** [1/3 reps filtered] | 1819.6 MB/s | **3307.1 MB/s** | 2365.0 MB/s [1/3 reps filtered] | 2170.6 MB/s |

_round-trip (mean) (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| gorilla:small-buffered / 64B / 30000 conns | **23.36ms** | 26.00ms | **23.43ms** | 26.76ms [1/3 reps filtered] | 27.92ms [1/3 reps filtered] | **26.28ms** |
| gorilla:small-buffered / 1KiB / 1 conns | **6.465µs** [1/3 reps filtered] | 9.874µs [1/3 reps filtered] | 9.266µs | **6.111µs** | 6.958µs | **6.139µs** [1/3 reps filtered] |
| gorilla:small-buffered / 1KiB / 10000 conns | **9.199ms** [1/3 reps filtered] | 10.26ms | **8.950ms** ±2% (range) | 10.95ms [1/3 reps filtered] | 12.80ms [1/3 reps filtered] | **10.44ms** |
| gorilla:baseline / 16KiB / 5000 conns | **22.83ms** [1/3 reps filtered] | 26.20ms ±3% (range) | 40.73ms [1/3 reps filtered] | **25.61ms** [1/3 reps filtered] | 42.52ms [1/3 reps filtered] | 33.83ms |
| gorilla:baseline / 256KiB / 1000 conns | **49.78ms** [1/3 reps filtered] | 60.71ms | 121.46ms [1/3 reps filtered] | **55.01ms** | 92.03ms ±1% (range) | 91.07ms [1/3 reps filtered] |
| gorilla:baseline / 4MiB / 100 conns | 133.18ms | **131.72ms** [1/3 reps filtered] | 230.50ms | **126.83ms** | 177.35ms [1/3 reps filtered] | 193.24ms |

_server allocs/op (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| gorilla:small-buffered / 64B / 30000 conns | **0.00004846** [1/3 reps filtered] | 9.004 | 0.0001086 ±1% (range) | **0.00004229** ±1% (range) | 2.000 [1/3 reps filtered] | 1.000 [1/3 reps filtered] |
| gorilla:small-buffered / 1KiB / 1 conns | 0.0002243 [1/3 reps filtered] | 9.001 [1/3 reps filtered] | **0.0001909** | **≈0** [1/3 reps filtered] | 5.003 [1/3 reps filtered] | 1.000 [1/3 reps filtered] |
| gorilla:small-buffered / 1KiB / 10000 conns | **0.00005738** ±1% (range) | 9.006 | 0.0001186 ±1% (range) | **0.00005269** [1/3 reps filtered] | 5.001 | 1.000 |
| gorilla:baseline / 16KiB / 5000 conns | **0.0002914** [1/3 reps filtered] | 9.357 [1/3 reps filtered] | 4.157 | **0.0002453** | 16.01 | 5.065 |
| gorilla:baseline / 256KiB / 1000 conns | **0.003178** | 27.49 [1/3 reps filtered] | 15.73 | **0.002583** | 23.03 | 11.99 |
| gorilla:baseline / 4MiB / 100 conns | **0.08288** [1/3 reps filtered] | 290.7 | 29.83 | 0.05532 ±5% (range) ⚠noisy | 31.22 | 17.34 [1/3 reps filtered] |

_server B/op (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| gorilla:small-buffered / 64B / 30000 conns | **0.004974 B** | 179.5 B | 0.02660 B ±31% (range) ⚠noisy | **0.005588 B** [1/3 reps filtered] | 520.0 B [1/3 reps filtered] | 16.02 B [1/3 reps filtered] |
| gorilla:small-buffered / 1KiB / 1 conns | **0.03332 B** [1/3 reps filtered] | 176.4 B | 0.05601 B | **0.02512 B** | 2184 B [1/3 reps filtered] | 16.14 B |
| gorilla:small-buffered / 1KiB / 10000 conns | **0.006020 B** ±4% (range) | 181.1 B | 0.02127 B ±5% (range) [1/3 reps filtered] ⚠noisy | 0.007086 B ±6% (range) ⚠noisy | 2184 B | 16.02 B [1/3 reps filtered] |
| gorilla:baseline / 16KiB / 5000 conns | 0.1031 B [1/3 reps filtered] ⚠noisy | 196.0 B ±1% (range) | 30865 B | 0.03495 B ±10% (range) ⚠noisy | 37841 B [1/3 reps filtered] | 28819 B |
| gorilla:baseline / 256KiB / 1000 conns | 3.588 B ±6% (range) [1/3 reps filtered] ⚠noisy | 510.2 B [1/3 reps filtered] | 1258112 B | 0.3624 B ±5% (range) ⚠noisy | 629715 B [1/3 reps filtered] | 791682 B [1/3 reps filtered] |
| gorilla:baseline / 4MiB / 100 conns | 2975 B ±28% (range) ⚠noisy | 31355 B ±110% (range) ⚠noisy | 24026400 B | 9.759 B ±25% (range) ⚠noisy | 9994083 B | 12591050 B [1/3 reps filtered] |

> Multiple benchmark methods are present. Compare the individual rows for each method.

## Broadcast fan-out

_delivery p99 at offered publish rate (lower is better)._

- **event loop**:
  - maws-engine
  - nbio
  - fib
- **goroutine per conn**:
  - maws-conn
  - gorilla
  - gws
- **All cells**:
  - broadcast write-message
  - serial application fan-out
  - server keepalive disabled
  - random
  - raw

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| 256B / 50000 conns / 1/s | 241.57ms | 261.62ms | **237.70ms** [1/3 reps filtered] | 261.75ms | 269.48ms | **260.83ms** |
| 1KiB / 10000 conns / 10/s | 36.37ms | 40.58ms [1/3 reps filtered] | **35.80ms** [1/3 reps filtered] | **39.99ms** [1/3 reps filtered] | 42.01ms | **40.27ms** |
| 16KiB / 50000 conns / 1/s | 338.69ms | 358.35ms | **327.68ms** | **366.74ms** | 387.45ms | **364.25ms** [1/3 reps filtered] |

_in-window deliveries/s (higher is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| 256B / 50000 conns / 1/s | **50.00k/s** | **50.00k/s** | **50.00k/s** | **50.00k/s** | **50.00k/s** | **50.00k/s** |
| 1KiB / 10000 conns / 10/s | **100.0k/s** | **100.0k/s** | **100.0k/s** | **100.0k/s** | **100.0k/s** | **100.0k/s** |
| 16KiB / 50000 conns / 1/s | **50.00k/s** | **50.00k/s** | **50.00k/s** | **50.00k/s** | **50.00k/s** | **50.00k/s** |

_delivery p50 (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| 256B / 50000 conns / 1/s | 121.77ms | 131.99ms | **120.00ms** | 132.06ms [1/3 reps filtered] | 136.31ms | **131.60ms** |
| 1KiB / 10000 conns / 10/s | 18.14ms | 20.12ms | **17.72ms** [1/3 reps filtered] | **19.83ms** [1/3 reps filtered] | 20.77ms | **20.04ms** |
| 16KiB / 50000 conns / 1/s | 169.02ms [1/3 reps filtered] | 179.31ms | **162.14ms** | **181.93ms** | 192.68ms [1/3 reps filtered] | **182.91ms** [1/3 reps filtered] |

_delivery p999 (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| 256B / 50000 conns / 1/s | **247.73ms** | 267.98ms [1/3 reps filtered] | **245.56ms** [1/3 reps filtered] | 269.48ms | 276.56ms | **268.04ms** [1/3 reps filtered] |
| 1KiB / 10000 conns / 10/s | 38.96ms | 43.45ms | **37.91ms** ±1% (range) | **42.76ms** ±2% (range) | 44.83ms | **42.76ms** |
| 16KiB / 50000 conns / 1/s | 355.21ms | 373.82ms | **348.00ms** [1/3 reps filtered] | **383.52ms** [1/3 reps filtered] | 402.52ms [1/3 reps filtered] | **374.73ms** [1/3 reps filtered] |

_allocs/delivery (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| 256B / 50000 conns / 1/s | **0.001276** | 5.230 | 0.06807 | **0.06759** [1/3 reps filtered] | 0.06764 | 0.6013 [1/3 reps filtered] |
| 1KiB / 10000 conns / 10/s | **0.0006317** | 5.024 | 0.007257 | **0.007124** | 0.007622 | 0.06065 |
| 16KiB / 50000 conns / 1/s | **0.001274** | 5.230 | 0.06820 | **0.06759** | 2.066 [1/3 reps filtered] | 0.6014 |

_B/delivery (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| 256B / 50000 conns / 1/s | **0.1313 B** [1/3 reps filtered] | 206.0 B | 0.5308 B ±27% (range) ⚠noisy | **3.847 B** | 3.861 B | 20.95 B |
| 1KiB / 10000 conns / 10/s | **0.06621 B** ±3% (range) | 200.8 B | 0.1236 B ±16% (range) ⚠noisy | **0.4299 B** | 0.6475 B [1/3 reps filtered] | 2.144 B |
| 16KiB / 50000 conns / 1/s | 0.2176 B [1/3 reps filtered] ⚠noisy | 206.1 B | 1.135 B ±2% (range) | **3.874 B** [1/3 reps filtered] | 76.53 B [1/3 reps filtered] | 21.60 B |

> Ranks delivery p99 at the same offered publish rate and subscriber population. In-window deliveries/s describes completed work during the publish window; deliveries completed during drain do not increase it. Complete delivery during drain alone does not establish sustainable throughput.

## Latency under load

_client-observed application RTT p99 (actual-send→receive) (lower is better)._

- **event loop**:
  - maws-engine
  - nbio
  - fib
- **goroutine per conn**:
  - maws-conn
  - gorilla
  - gws
- **All cells**:
  - schedule v1
  - 3s warmup/1m0s window
  - gorilla buffers 4096/4096B
  - physical-cores-v1
  - server keepalive disabled
  - random
  - raw

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| 1KiB / 100 conns / 50000/s | **45.79µs** | 104.3µs | 68.35µs | **70.21µs** | 131.4µs [1/3 reps filtered] | **69.95µs** |
| 1KiB / 1000 conns / 50000/s | **47.57µs** [1/3 reps filtered] | 104.7µs | 68.99µs | **76.99µs** | **77.63µs** [1/3 reps filtered] | **76.67µs** |
| 1KiB / 10000 conns / 50000/s | **50.81µs** | 64.38µs ±2% (range) | 68.93µs ±2% (range) | 77.66µs [1/3 reps filtered] | 82.17µs | **74.69µs** |
| 32KiB / 10000 conns / 25000/s | **101.0µs** | 111.1µs ±1% (range) | 152.1µs | **103.3µs** [1/3 reps filtered] | 178.8µs ±1% (range) | 119.6µs |
| 64KiB / 10000 conns / 12500/s | **134.4µs** | 141.2µs | 195.5µs [1/3 reps filtered] | **131.2µs** | 198.3µs [1/3 reps filtered] | 165.8µs |

_client-observed application RTT p50 (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| 1KiB / 100 conns / 50000/s | **22.18µs** | 27.05µs [1/3 reps filtered] | 24.46µs | 30.54µs | 31.15µs | **30.41µs** |
| 1KiB / 1000 conns / 50000/s | **22.83µs** | 27.63µs | 24.98µs [1/3 reps filtered] | **31.93µs** | 34.59µs | **32.08µs** |
| 1KiB / 10000 conns / 50000/s | **19.20µs** | 21.42µs | 20.38µs | 27.42µs ±3% (range) | **20.24µs** | 29.89µs |
| 32KiB / 10000 conns / 25000/s | **55.77µs** | 60.77µs | 63.07µs | **57.41µs** | 61.25µs | 58.34µs |
| 64KiB / 10000 conns / 12500/s | **96.70µs** | 102.5µs | 106.7µs [1/3 reps filtered] | **97.63µs** [1/3 reps filtered] | 100.2µs | **97.66µs** |

_client-observed application RTT p999 (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| 1KiB / 100 conns / 50000/s | **92.86µs** ±1% (range) | 131.6µs | 109.2µs ±2% (range) | **122.3µs** ±1% (range) | 308.5µs ±2% (range) | **124.8µs** ±2% (range) |
| 1KiB / 1000 conns / 50000/s | **113.9µs** ±6% (range) ⚠noisy | 160.4µs ±1% (range) | **121.3µs** ±4% (range) | **140.0µs** ±3% (range) | 296.7µs ±5% (range) ⚠noisy | **145.2µs** ±1% (range) |
| 1KiB / 10000 conns / 50000/s | **254.7µs** | 292.6µs ±5% (range) | **253.2µs** ±2% (range) | **270.6µs** | 279.0µs ±1% (range) | **266.5µs** ±3% (range) |
| 32KiB / 10000 conns / 25000/s | **431.6µs** [1/3 reps filtered] | **515.3µs** [1/3 reps filtered] ⚠noisy | **466.2µs** [1/3 reps filtered] ⚠noisy | **465.2µs** ±4% (range) | 546.8µs ±4% (range) | **463.9µs** [1/3 reps filtered] |
| 64KiB / 10000 conns / 12500/s | **325.4µs** | 351.9µs [1/3 reps filtered] | 393.5µs ±2% (range) | **331.0µs** [1/3 reps filtered] | 490.0µs ±2% (range) | 474.6µs ±3% (range) |

_end-to-end p99 (intended→recv, incl. send-grid lag) (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| 1KiB / 100 conns / 50000/s | **1.108ms** | 1.126ms | 1.110ms | **1.119ms** | 1.122ms | **1.119ms** |
| 1KiB / 1000 conns / 50000/s | **1.109ms** | 1.127ms | 1.111ms | **1.122ms** | 1.125ms | **1.122ms** |
| 1KiB / 10000 conns / 50000/s | 1.098ms | 327.2µs ±14% (range) ⚠noisy | 1.032ms ±2% (range) | 1.122ms | **1.117ms** | 1.123ms |
| 32KiB / 10000 conns / 25000/s | **119.5µs** | 131.2µs [1/3 reps filtered] | 178.8µs | **123.5µs** | 237.1µs ±1% (range) | 144.9µs |
| 64KiB / 10000 conns / 12500/s | **177.2µs** | 180.5µs | 236.9µs | **172.2µs** | 266.2µs ±2% (range) | 202.1µs |

_send-grid lag p99 (generator health) (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| 1KiB / 100 conns / 50000/s | 1.082ms | **1.074ms** | 1.078ms | **1.079ms** | 1.080ms | **1.079ms** |
| 1KiB / 1000 conns / 50000/s | 1.082ms | **1.074ms** | 1.078ms | **1.079ms** | 1.083ms | **1.079ms** |
| 1KiB / 10000 conns / 50000/s | 1.067ms | 193.4µs ±34% (range) ⚠noisy | 988.2µs ±2% (range) | 1.077ms | **1.070ms** | 1.079ms |
| 32KiB / 10000 conns / 25000/s | **29.49µs** | 30.98µs ±1% (range) | 57.95µs ±1% (range) | **31.71µs** ±1% (range) | 39.49µs | 35.36µs |
| 64KiB / 10000 conns / 12500/s | 51.07µs ±2% (range) | **46.88µs** [1/3 reps filtered] | 77.44µs | **47.17µs** | 55.95µs [1/3 reps filtered] | 49.28µs |

## Idle connection memory

_bytes/conn (lower is better)._

- **event loop**:
  - maws-engine
  - nbio
  - fib
- **goroutine per conn**:
  - maws-conn
  - gorilla
  - gws

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| random / 0B | **407.7 B** | 782.5 B | 494.6 B | **13612 B** | 17266 B | 13616 B |

_goroutines/conn (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| random / 0B | **0.00** | **0.00** | **0.00** | **1.000** | **1.000** | **1.000** |

_heap/conn (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | gws |
| --- | --- | --- | --- | --- | --- | --- |
| random / 0B | **356.0 B** | 714.7 B | 467.5 B | 12613 B | **12214 B** | 16581 B |

> Caveat: bytes/conn is RSS-derived and THP/GOGC-sensitive. It compares libraries measured on one host in one run; no figure here is an absolute SLA.

> goroutines/conn is 0 for an event-loop runtime by construction: it is the win that model is for, not a measurement that failed.

## Footnotes & disclosed asymmetries

- Callback-delivery libraries (maws-engine, maws-engine-klauspost, nbio, fib, gws) hand the server code a read buffer they reuse across messages, which favours them on server b/op and allocs/op. What a pull-based library costs there follows its read path rather than its group - a freshly allocated message per read, a caller-supplied buffer, or a stream copied through the library's own. Callback delivery is not how this report groups: gws hands messages to a callback but still blocks one goroutine per connection, so it ranks with the goroutine per conn peers.
- Latency ranks on client-observed application RTT p99, from WriteMessage start to ReadMessage return. It includes client framing, masking, socket writes, transport, server work and client reads/scheduling. End-to-end latency starts at the intended send-grid time. Send-grid lag is measured separately; more than 1% of scheduled sends over 50 ms late invalidates the generator. Incomplete schedules and invalid or duplicate echoes cannot supply ranked measurements.
- Echo load method: gorilla:baseline.
- Echo load method: gorilla:small-buffered.
- Idle workload sockets: TCP keepalive off on client and server. Control-channel TCP settings are unchanged.
- maws-engine uses http,1-listener,auto-workers,disabled-spin.
