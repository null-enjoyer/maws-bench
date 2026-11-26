# maws-bench report

[All reports and export notes](README.md) · [HTML](deflate.html) · [Data](data.zip)

| field | value |
|---|---|
| host | linux/amd64 (kernel 7.3.5) |
| os | NixOS 26.11 (Zokor) |
| go | go1.27.4 |
| preset | deflate |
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
| conntrack | 9 / 2000500 in use |
| conntrack timeouts | close 10s / time-wait 120s / fin-wait 120s |
| ephemeral ports | 1024-65535 |
| lib versions | coder v1.8.15, fib v1.8.0, gobwas v1.5.0, gorilla v1.5.3, gws v1.10.2, maws unreleased, nbio v1.7.2 |
| generated | 2026-11-26T01:31:35Z |
| harness git sha | b8a2466c348c6da8719d872de4a2bf83bf1215ba |
| source github.com/null-enjoyer/maws | 1cc88c748cb0660be2fbcb5b1cda013cc61cacef (dirty), sha256 17e6e5629f7929ef06ab42b48168efe00d10e28ab0d545695d2ea6a9f237c2e5 |

## Preset

_The exact preset parameters this run was launched with (resolved from `presets.yml`)._

```yaml
deflate:
  base_epoll: maws-engine
  base_gpc: maws-conn
  base_stream: maws-stream
  broadcast-fanout: serial
  broadcast-method: write-message
  broadcast-probes: "0"
  churn-timing: ready-workers
  duration: 3s
  echo-client: baseline
  engine-acceptors: default
  engine-admission: http
  engine-spin: disabled
  engine-workers: auto
  libs: [ maws-conn, maws-engine, maws-stream, gorilla, gorilla-stream, coder, coder-stream, nbio, fib ]
  reps: 3
  server-keepalive: disabled
  warmup: 1s
  workloads:
    echo:
      compression: [ deflate ]
      connections: [ 100, 1000 ]
      message-size: [ 4KiB, 64KiB, 1MiB ]
      payload: [ json, prose, random ]
```

## Overview

The maws-bench harness measures 9 Go WebSocket libraries across 1 workload. The server and the load generator run as separate processes over loopback TCP; each cell is the median of repeated runs. When the load generator cannot sustain the offered rate the cell is load-limited and tagged accordingly (see the reading legend below).

Comparison groups:

- **event loop** (by concurrency model):
  - maws-engine (baseline)
  - nbio
  - fib
- **goroutine per conn** (by concurrency model):
  - maws-conn (baseline)
  - gorilla
  - coder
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
| Echo throughput | json / 4KiB / 100 conns | maws-engine +10% (nbio) | maws-conn +14% (gorilla) | maws-stream +26% (gorilla-stream) |
| Echo throughput | prose / 4KiB / 100 conns | maws-engine +10% (nbio) | maws-conn +17% (gorilla) | maws-stream +30% (gorilla-stream) |
| Echo throughput | random / 4KiB / 100 conns | maws-engine +9% (nbio) | maws-conn +36% (coder) | maws-stream +83% (gorilla-stream) |
| Echo throughput | json / 4KiB / 1000 conns | maws-engine +5% (nbio) | maws-conn +13% (coder) | maws-stream +28% (gorilla-stream) |
| Echo throughput | prose / 4KiB / 1000 conns | maws-engine +8% (nbio) | maws-conn +14% (coder) | maws-stream +32% (gorilla-stream) |
| Echo throughput | random / 4KiB / 1000 conns | maws-engine +9% (nbio) | maws-conn +35% (gorilla) | maws-stream +80% (gorilla-stream) |
| Echo throughput | json / 64KiB / 100 conns | maws-engine +16% (nbio) | maws-conn +22% (coder) | maws-stream +13% (gorilla-stream) |
| Echo throughput | prose / 64KiB / 100 conns | maws-engine +9% (nbio) | maws-conn +20% (gorilla) | maws-stream +10% (gorilla-stream) |
| Echo throughput | random / 64KiB / 100 conns | maws-engine ~tie (nbio) | maws-conn +32% (gorilla) | maws-stream ~tie (coder-stream) |
| Echo throughput | json / 64KiB / 1000 conns | maws-engine +16% (nbio) | maws-conn +20% (coder) | maws-stream +14% (gorilla-stream) |
| Echo throughput | prose / 64KiB / 1000 conns | maws-engine +10% (nbio) | maws-conn +19% (coder) | maws-stream +11% (gorilla-stream) |
| Echo throughput | random / 64KiB / 1000 conns | maws-engine ~tie (nbio) | maws-conn +32% (coder) | maws-stream ~tie (gorilla-stream) |
| Echo throughput | json / 1MiB / 100 conns | maws-engine +16% (nbio) | maws-conn +20% (coder) | maws-stream +12% (gorilla-stream) |
| Echo throughput | prose / 1MiB / 100 conns | maws-engine +10% (nbio) | maws-conn +18% (coder) | maws-stream +8% (gorilla-stream) |
| Echo throughput | random / 1MiB / 100 conns | maws-engine +16% (nbio) | maws-conn +16% (gorilla) | maws-stream -27% (gorilla-stream) |
| Echo throughput | json / 1MiB / 1000 conns | maws-engine +13% (nbio) | maws-conn +21% (coder) | maws-stream +14% (gorilla-stream) |
| Echo throughput | prose / 1MiB / 1000 conns | maws-engine +7% (nbio) | maws-conn +18% (gorilla) | maws-stream +12% (gorilla-stream) |
| Echo throughput | random / 1MiB / 1000 conns | maws-engine +21% (nbio) | maws-conn +8% (gorilla) | maws-stream -37% (gorilla-stream) |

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
- **streaming API**:
  - maws-stream
  - gorilla-stream
  - coder-stream
- **All cells**:
  - gorilla:baseline
  - server keepalive disabled
  - deflate stdlib go1.27.4 level 1 threshold 1B window 15 no context takeover

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| json / 4KiB / 100 conns | **1167.0 MB/s** | 1059.0 MB/s | 999.6 MB/s [1/3 reps filtered] | **1080.3 MB/s** [1/3 reps filtered] | 946.5 MB/s | 938.1 MB/s | **1068.3 MB/s** [1/3 reps filtered] | 845.2 MB/s | 802.6 MB/s |
| prose / 4KiB / 100 conns | **1291.0 MB/s** [1/3 reps filtered] | 1171.8 MB/s | 1080.7 MB/s | **1201.7 MB/s** [1/3 reps filtered] | 1030.9 MB/s [1/3 reps filtered] | 1015.1 MB/s | **1189.9 MB/s** [1/3 reps filtered] | 916.1 MB/s ±1% (range) | 871.6 MB/s |
| random / 4KiB / 100 conns | **2397.0 MB/s** [1/3 reps filtered] | 2195.2 MB/s | 1368.0 MB/s [1/3 reps filtered] | **2082.7 MB/s** [1/3 reps filtered] | 1524.0 MB/s ±1% (range) | 1527.6 MB/s [1/3 reps filtered] | **2073.7 MB/s** ±1% (range) | 1132.8 MB/s [1/3 reps filtered] | 1035.9 MB/s [1/3 reps filtered] |
| json / 4KiB / 1000 conns | **1179.6 MB/s** [1/3 reps filtered] | 1118.8 MB/s [1/3 reps filtered] | 1011.8 MB/s [1/3 reps filtered] | **1119.1 MB/s** | 986.9 MB/s | 989.8 MB/s [1/3 reps filtered] | **1108.3 MB/s** | 868.4 MB/s | 844.8 MB/s |
| prose / 4KiB / 1000 conns | **1298.6 MB/s** | 1199.6 MB/s | 1093.8 MB/s [1/3 reps filtered] | **1213.8 MB/s** | 1062.6 MB/s ±2% (range) | 1065.4 MB/s [1/3 reps filtered] | **1217.6 MB/s** | 924.9 MB/s [1/3 reps filtered] | 888.1 MB/s |
| random / 4KiB / 1000 conns | **2009.0 MB/s** [1/3 reps filtered] | 1849.5 MB/s ±4% (range) | 1209.7 MB/s | **1775.2 MB/s** ±1% (range) | 1317.8 MB/s ±1% (range) | 1300.6 MB/s | **1747.0 MB/s** [1/3 reps filtered] | 972.6 MB/s | 965.2 MB/s [1/3 reps filtered] |
| json / 64KiB / 100 conns | **1759.0 MB/s** | 1519.6 MB/s ±2% (range) | 1299.6 MB/s | **1704.6 MB/s** | 1383.2 MB/s | 1398.1 MB/s | **1684.0 MB/s** | 1489.3 MB/s [1/3 reps filtered] | 1435.8 MB/s [1/3 reps filtered] |
| prose / 64KiB / 100 conns | **2000.5 MB/s** | 1842.1 MB/s | 1535.8 MB/s [1/3 reps filtered] | **1966.5 MB/s** | 1634.6 MB/s | 1632.5 MB/s | **1943.7 MB/s** | 1766.1 MB/s [1/3 reps filtered] | 1706.1 MB/s [1/3 reps filtered] |
| random / 64KiB / 100 conns | **3902.0 MB/s** | **3912.9 MB/s** [1/3 reps filtered] | 1355.4 MB/s ±1% (range) | **3332.4 MB/s** [1/3 reps filtered] | 2520.8 MB/s [1/3 reps filtered] | 2456.5 MB/s ±4% (range) | **3405.3 MB/s** [1/3 reps filtered] | **3458.9 MB/s** | **3468.6 MB/s** [1/3 reps filtered] |
| json / 64KiB / 1000 conns | **1972.3 MB/s** | 1703.9 MB/s [1/3 reps filtered] | 1407.4 MB/s [1/3 reps filtered] | **1900.0 MB/s** [1/3 reps filtered] | 1534.6 MB/s | 1583.8 MB/s | **1885.1 MB/s** | 1652.4 MB/s | 1598.0 MB/s |
| prose / 64KiB / 1000 conns | **2226.3 MB/s** [1/3 reps filtered] | 2028.4 MB/s [1/3 reps filtered] | 1682.7 MB/s | **2153.0 MB/s** | 1789.5 MB/s | 1810.3 MB/s [1/3 reps filtered] | **2135.7 MB/s** | 1927.5 MB/s [1/3 reps filtered] | 1881.2 MB/s |
| random / 64KiB / 1000 conns | **4121.2 MB/s** ±1% (range) | **4234.9 MB/s** [1/3 reps filtered] | 1483.6 MB/s [1/3 reps filtered] | **3635.6 MB/s** ±1% (range) | 2729.3 MB/s | 2744.6 MB/s [1/3 reps filtered] | **3682.9 MB/s** | **3814.9 MB/s** [1/3 reps filtered] | **3809.0 MB/s** |
| json / 1MiB / 100 conns | **1848.3 MB/s** [1/3 reps filtered] | 1590.2 MB/s [1/3 reps filtered] | 1350.7 MB/s [1/3 reps filtered] | **1839.6 MB/s** | 1511.0 MB/s | 1532.3 MB/s | **1832.6 MB/s** | 1637.5 MB/s | 1582.0 MB/s |
| prose / 1MiB / 100 conns | **2140.8 MB/s** | 1945.5 MB/s | 1617.8 MB/s [1/3 reps filtered] | **2125.8 MB/s** [1/3 reps filtered] | 1797.6 MB/s | 1801.8 MB/s | **2121.6 MB/s** | 1961.2 MB/s | 1907.7 MB/s |
| random / 1MiB / 100 conns | **2876.2 MB/s** | 2487.2 MB/s [1/3 reps filtered] | 1153.4 MB/s | **2865.8 MB/s** | 2476.6 MB/s [1/3 reps filtered] | 2028.6 MB/s | 2907.0 MB/s | **3704.6 MB/s** [1/3 reps filtered] | **3694.7 MB/s** [1/3 reps filtered] |
| json / 1MiB / 1000 conns | **1738.5 MB/s** | 1535.5 MB/s ±4% (range) | 1291.8 MB/s ±1% (range) | **1740.3 MB/s** | 1440.4 MB/s [1/3 reps filtered] | 1441.8 MB/s | **1723.9 MB/s** | 1506.1 MB/s ±2% (range) | 1454.7 MB/s ±1% (range) |
| prose / 1MiB / 1000 conns | **2041.2 MB/s** | 1905.3 MB/s | 1566.6 MB/s ±3% (range) | **2040.2 MB/s** | 1732.6 MB/s | 1711.8 MB/s [1/3 reps filtered] | **2047.2 MB/s** [1/3 reps filtered] | 1824.9 MB/s | 1768.8 MB/s [1/3 reps filtered] |
| random / 1MiB / 1000 conns | **2514.8 MB/s** | 2084.2 MB/s [1/3 reps filtered] | 1115.7 MB/s [1/3 reps filtered] | **2584.0 MB/s** | 2394.8 MB/s [1/3 reps filtered] | 2010.5 MB/s [1/3 reps filtered] | 2586.8 MB/s | **3539.3 MB/s** ±1% (range) | **3532.1 MB/s** [1/3 reps filtered] |

_round-trip (mean) (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| json / 4KiB / 100 conns | **351.0µs** | 386.8µs | 409.8µs [1/3 reps filtered] | **379.2µs** [1/3 reps filtered] | 432.8µs | 436.6µs | **383.4µs** [1/3 reps filtered] | 484.6µs | 510.4µs |
| prose / 4KiB / 100 conns | **317.3µs** [1/3 reps filtered] | 349.5µs | 379.0µs | **340.8µs** [1/3 reps filtered] | 397.3µs [1/3 reps filtered] | 403.5µs | **344.2µs** [1/3 reps filtered] | 447.1µs ±1% (range) | 469.9µs |
| random / 4KiB / 100 conns | **170.9µs** [1/3 reps filtered] | 186.6µs | 299.4µs [1/3 reps filtered] | **196.7µs** [1/3 reps filtered] | 268.8µs ±1% (range) | 268.1µs [1/3 reps filtered] | **197.5µs** ±1% (range) | 361.6µs [1/3 reps filtered] | 395.4µs [1/3 reps filtered] |
| json / 4KiB / 1000 conns | **3.473ms** [1/3 reps filtered] | 3.661ms [1/3 reps filtered] | 4.048ms [1/3 reps filtered] | **3.660ms** | 4.150ms | 4.138ms [1/3 reps filtered] | **3.696ms** | 4.717ms | 4.848ms |
| prose / 4KiB / 1000 conns | **3.154ms** | 3.415ms | 3.745ms [1/3 reps filtered] | **3.375ms** | 3.855ms ±2% (range) | 3.845ms [1/3 reps filtered] | **3.364ms** | 4.428ms [1/3 reps filtered] | 4.612ms |
| random / 4KiB / 1000 conns | **2.039ms** [1/3 reps filtered] | 2.215ms ±4% (range) | 3.386ms | **2.307ms** ±1% (range) | 3.108ms ±1% (range) | 3.149ms | **2.345ms** [1/3 reps filtered] | 4.211ms | 4.244ms [1/3 reps filtered] |
| json / 64KiB / 100 conns | **3.726ms** | 4.313ms ±2% (range) | 5.043ms | **3.845ms** | 4.738ms | 4.688ms | **3.892ms** | 4.401ms [1/3 reps filtered] | 4.564ms [1/3 reps filtered] |
| prose / 64KiB / 100 conns | **3.276ms** | 3.558ms | 4.267ms [1/3 reps filtered] | **3.333ms** | 4.009ms | 4.014ms | **3.372ms** | 3.711ms [1/3 reps filtered] | 3.841ms [1/3 reps filtered] |
| random / 64KiB / 100 conns | **1.680ms** | **1.675ms** [1/3 reps filtered] | 4.835ms ±1% (range) | **1.967ms** [1/3 reps filtered] | 2.600ms [1/3 reps filtered] | 2.668ms ±4% (range) | **1.925ms** [1/3 reps filtered] | **1.895ms** | **1.889ms** [1/3 reps filtered] |
| json / 64KiB / 1000 conns | **33.23ms** | 38.46ms [1/3 reps filtered] | 46.57ms [1/3 reps filtered] | **34.49ms** [1/3 reps filtered] | 42.71ms | 41.38ms | **34.77ms** | 39.66ms | 41.01ms |
| prose / 64KiB / 1000 conns | **29.44ms** [1/3 reps filtered] | 32.31ms [1/3 reps filtered] | 38.95ms | **30.44ms** | 36.62ms | 36.20ms [1/3 reps filtered] | **30.69ms** | 34.00ms [1/3 reps filtered] | 34.84ms |
| random / 64KiB / 1000 conns | **15.90ms** ±1% (range) | **15.48ms** [1/3 reps filtered] | 44.17ms [1/3 reps filtered] | **18.03ms** ±1% (range) | 24.01ms | 23.88ms [1/3 reps filtered] | **17.79ms** ±1% (range) | **17.18ms** [1/3 reps filtered] | **17.21ms** |
| json / 1MiB / 100 conns | **56.73ms** [1/3 reps filtered] | 65.94ms [1/3 reps filtered] | 77.63ms [1/3 reps filtered] | **57.00ms** | 69.40ms | 68.43ms | **57.22ms** | 64.03ms | 66.28ms |
| prose / 1MiB / 100 conns | **48.98ms** | 53.90ms | 64.82ms [1/3 reps filtered] | **49.33ms** [1/3 reps filtered] | 58.33ms | 58.20ms | **49.42ms** | 53.47ms | 54.97ms |
| random / 1MiB / 100 conns | **36.46ms** | 42.16ms [1/3 reps filtered] | 90.91ms | **36.59ms** | 42.34ms [1/3 reps filtered] | 51.69ms | 36.07ms | **28.30ms** [1/3 reps filtered] | **28.38ms** [1/3 reps filtered] |
| json / 1MiB / 1000 conns | **603.14ms** | 682.90ms ±4% (range) | 811.69ms ±1% (range) | **602.53ms** | 727.98ms [1/3 reps filtered] | 727.27ms | **608.27ms** | 696.22ms ±2% (range) | 720.81ms ±1% (range) |
| prose / 1MiB / 1000 conns | **513.70ms** | 550.36ms | 669.34ms ±3% (range) | **513.96ms** | 605.20ms | 612.56ms [1/3 reps filtered] | **512.21ms** [1/3 reps filtered] | 574.60ms | 592.83ms [1/3 reps filtered] |
| random / 1MiB / 1000 conns | **416.96ms** | 503.10ms [1/3 reps filtered] | 939.85ms [1/3 reps filtered] | **405.79ms** | 437.86ms [1/3 reps filtered] | 521.56ms [1/3 reps filtered] | 405.35ms | **295.67ms** [1/3 reps filtered] | **296.87ms** [1/3 reps filtered] |

_server allocs/op (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| json / 4KiB / 100 conns | **0.002262** ±1% (range) | 22.02 | 7.194 [1/3 reps filtered] | **0.002175** ±3% (range) | 20.12 [1/3 reps filtered] | 12.16 | **2.002** [1/3 reps filtered] | 12.23 | 4.267 |
| prose / 4KiB / 100 conns | **0.002023** | 23.01 [1/3 reps filtered] | 8.188 | **0.001877** [1/3 reps filtered] | 21.14 [1/3 reps filtered] | 13.15 | **2.002** | 13.23 [1/3 reps filtered] | 5.266 |
| random / 4KiB / 100 conns | **0.001163** [1/3 reps filtered] | 19.08 | 7.286 | 0.001281 ±6% (range) ⚠noisy | 17.11 | 9.115 | 2.002 | 9.204 | **1.276** |
| json / 4KiB / 1000 conns | **0.002244** ±2% (range) | 22.01 | 7.169 | 0.005401 ±33% (range) ⚠noisy | 20.18 | 12.16 [1/3 reps filtered] | **2.007** [1/3 reps filtered] | 12.22 | 4.197 |
| prose / 4KiB / 1000 conns | **0.002050** [1/3 reps filtered] | 23.01 [1/3 reps filtered] | 8.159 | 0.005034 [1/3 reps filtered] ⚠noisy | 21.17 [1/3 reps filtered] | 13.15 [1/3 reps filtered] | **2.006** [1/3 reps filtered] | 13.24 | 5.230 |
| random / 4KiB / 1000 conns | **0.001367** ±3% (range) | 19.05 [1/3 reps filtered] | 7.190 | 0.002984 ±5% (range) ⚠noisy | 17.17 | 9.146 | 2.004 | 9.244 | **1.218** [1/3 reps filtered] |
| json / 64KiB / 100 conns | **0.02340** [1/3 reps filtered] | 23.17 [1/3 reps filtered] | 18.48 [1/3 reps filtered] | **0.01619** ±1% (range) | 29.65 | 22.07 | **2.016** [1/3 reps filtered] | 13.33 | 5.335 |
| prose / 64KiB / 100 conns | **0.02054** [1/3 reps filtered] | 26.22 [1/3 reps filtered] | 20.15 [1/3 reps filtered] | **0.01407** ±3% (range) | 32.57 | 25.04 [1/3 reps filtered] | **2.014** [1/3 reps filtered] | 16.33 | 8.367 |
| random / 64KiB / 100 conns | **0.01039** [1/3 reps filtered] | 25.77 [1/3 reps filtered] | 21.45 | **0.008594** | 27.35 [1/3 reps filtered] | 17.40 [1/3 reps filtered] | 2.008 [1/3 reps filtered] | 11.37 | **1.378** |
| json / 64KiB / 1000 conns | **0.02099** ±1% (range) | 23.03 | 17.41 | **0.01649** | 28.83 [1/3 reps filtered] | 20.85 [1/3 reps filtered] | **2.016** | 13.21 | 5.239 |
| prose / 64KiB / 1000 conns | **0.01829** [1/3 reps filtered] | 26.05 | 19.17 | 0.01424 [1/3 reps filtered] ⚠noisy | 31.88 | 23.86 [1/3 reps filtered] | **2.014** | 16.22 | 8.213 |
| random / 64KiB / 1000 conns | **0.01011** ±2% (range) | 24.45 | 19.58 [1/3 reps filtered] | **0.008848** [1/3 reps filtered] | 26.71 [1/3 reps filtered] | 16.60 | 2.008 | 11.24 | **1.194** |
| json / 1MiB / 100 conns | **0.3476** [1/3 reps filtered] | 63.91 | 73.28 [1/3 reps filtered] | **0.2430** [1/3 reps filtered] | 63.51 | 60.02 | **2.244** | 33.45 | 25.52 |
| prose / 1MiB / 100 conns | **0.2963** ±1% (range) | 101.7 | 113.3 [1/3 reps filtered] | **0.1998** [1/3 reps filtered] | 106.5 | 102.7 | **2.210** | 76.47 | 68.51 [1/3 reps filtered] |
| random / 1MiB / 100 conns | **0.2218** | 91.73 [1/3 reps filtered] | 49.57 | **0.1511** | 72.98 | 34.23 | 2.148 | 41.41 | **1.387** [1/3 reps filtered] |
| json / 1MiB / 1000 conns | **0.3389** ±3% (range) | 64.09 | 67.05 [1/3 reps filtered] | 0.2533 ±9% (range) ⚠noisy | 59.42 [1/3 reps filtered] | 52.93 [1/3 reps filtered] | **2.265** [1/3 reps filtered] | 33.30 [1/3 reps filtered] | 25.39 [1/3 reps filtered] |
| prose / 1MiB / 1000 conns | **0.2962** ±3% (range) | 100.5 [1/3 reps filtered] | 107.3 | 0.2365 ±14% (range) ⚠noisy | 102.3 | 95.63 | **2.271** ±2% (range) | 76.43 [1/3 reps filtered] | 68.31 [1/3 reps filtered] |
| random / 1MiB / 1000 conns | **0.2443** ±2% (range) | 84.70 [1/3 reps filtered] | 43.85 | **0.1761** | 67.54 [1/3 reps filtered] | 28.14 | 2.174 [1/3 reps filtered] | 41.37 | **1.293** ±5% (range) |

_server B/op (lower is better)._

| params | maws-engine | nbio | fib | maws-conn | gorilla | coder | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| json / 4KiB / 100 conns | 2.166 B [1/3 reps filtered] ⚠noisy | 992.0 B ±2% (range) [1/3 reps filtered] ⚠noisy | 16595 B | 0.3640 B ±12% (range) ⚠noisy | 14907 B [1/3 reps filtered] | 15116 B ±2% (range) | **32.49 B** [1/3 reps filtered] | 40194 B | 42174 B [1/3 reps filtered] |
| prose / 4KiB / 100 conns | 0.2234 B ±7% (range) [1/3 reps filtered] ⚠noisy | 873.3 B [1/3 reps filtered] ⚠noisy | 16407 B [1/3 reps filtered] | 0.2779 B [1/3 reps filtered] ⚠noisy | 15524 B [1/3 reps filtered] | 15104 B ±2% (range) | **32.58 B** ±1% (range) | 40179 B ±1% (range) | 42149 B |
| random / 4KiB / 100 conns | 0.5913 B ±3% (range) [1/3 reps filtered] ⚠noisy | 772.1 B ±2% (range) | 27034 B | 2.268 B ±96% (range) ⚠noisy | 14199 B ±3% (range) | 13957 B ±1% (range) | **32.83 B** ±2% (range) | 38443 B | 43377 B |
| json / 4KiB / 1000 conns | 1.210 B ±77% (range) ⚠noisy | 942.5 B ±22% (range) ⚠noisy | 15374 B | 124.1 B ±38% (range) ⚠noisy | 14519 B [1/3 reps filtered] | 14011 B [1/3 reps filtered] | 173.4 B [1/3 reps filtered] ⚠noisy | 39305 B | 37311 B ±1% (range) |
| prose / 4KiB / 1000 conns | 0.2449 B ±4% (range) [1/3 reps filtered] ⚠noisy | 955.5 B ±8% (range) ⚠noisy | 15284 B [1/3 reps filtered] | 88.32 B ±32% (range) ⚠noisy | 13918 B [1/3 reps filtered] | 13787 B ±1% (range) | 154.5 B ±3% (range) [1/3 reps filtered] ⚠noisy | 40080 B | 37831 B |
| random / 4KiB / 1000 conns | 2.283 B ±72% (range) ⚠noisy | 785.5 B ±25% (range) ⚠noisy | 25269 B | 60.54 B ±26% (range) ⚠noisy | 13835 B ±1% (range) | 13591 B | **66.31 B** [1/3 reps filtered] | 39071 B ±1% (range) | 37440 B [1/3 reps filtered] |
| json / 64KiB / 100 conns | 33.23 B ±61% (range) ⚠noisy | 1147 B [1/3 reps filtered] ⚠noisy | 313178 B ±1% (range) | 3.165 B ±32% (range) ⚠noisy | 201470 B ±2% (range) | 196216 B | 34.60 B ±1% (range) [1/3 reps filtered] ⚠noisy | 41317 B [1/3 reps filtered] | 43339 B [1/3 reps filtered] |
| prose / 64KiB / 100 conns | 37.71 B [1/3 reps filtered] ⚠noisy | 1348 B [1/3 reps filtered] ⚠noisy | 284405 B [1/3 reps filtered] | 3.559 B ±52% (range) ⚠noisy | 198493 B [1/3 reps filtered] | 195501 B | **34.08 B** ±1% (range) | 42619 B ±2% (range) | 44903 B |
| random / 64KiB / 100 conns | 2.394 B ±8% (range) [1/3 reps filtered] ⚠noisy | 798.0 B [1/3 reps filtered] ⚠noisy | 634297 B | 4.573 B ±64% (range) ⚠noisy | 184959 B [1/3 reps filtered] | 190469 B | **33.23 B** [1/3 reps filtered] | 42368 B | 43192 B [1/3 reps filtered] |
| json / 64KiB / 1000 conns | 11.80 B ±83% (range) ⚠noisy | 868.4 B [1/3 reps filtered] ⚠noisy | 281076 B | 3.312 B ±40% (range) ⚠noisy | 162620 B [1/3 reps filtered] | 158945 B | **34.05 B** [1/3 reps filtered] | 37917 B | 39044 B ±2% (range) |
| prose / 64KiB / 1000 conns | 2.387 B ±19% (range) [1/3 reps filtered] ⚠noisy | 1507 B ±16% (range) ⚠noisy | 256705 B | 1.848 B ±3% (range) [1/3 reps filtered] ⚠noisy | 163722 B ±1% (range) | 159715 B | **35.09 B** ±4% (range) | 38731 B | 38716 B ±2% (range) |
| random / 64KiB / 1000 conns | 7.849 B ±76% (range) ⚠noisy | 804.5 B ±15% (range) ⚠noisy | 565998 B | 1.114 B ±5% (range) ⚠noisy | 155152 B | 154582 B | 39.31 B [1/3 reps filtered] ⚠noisy | 39273 B ±2% (range) | 37781 B |
| json / 1MiB / 100 conns | **1969 B** ±8% (range) [1/3 reps filtered] ⚠noisy | **6367 B** ±77% (range) ⚠noisy | 6099722 B | 2217 B ±5% (range) [1/3 reps filtered] ⚠noisy | 2509505 B | 2898712 B | 1746 B ±88% (range) ⚠noisy | 38867 B | 41104 B ±2% (range) |
| prose / 1MiB / 100 conns | 619.6 B ±13% (range) [1/3 reps filtered] ⚠noisy | 6896 B ±4% (range) [1/3 reps filtered] ⚠noisy | 5169872 B | 90.38 B ±24% (range) [1/3 reps filtered] ⚠noisy | 2514795 B | 2721165 B | 661.4 B ±8% (range) [1/3 reps filtered] ⚠noisy | 43234 B ±4% (range) | 44946 B [1/3 reps filtered] |
| random / 1MiB / 100 conns | **1663 B** ±38% (range) ⚠noisy | **2126 B** ±2% (range) [1/3 reps filtered] ⚠noisy | 11718625 B | 627.3 B [1/3 reps filtered] ⚠noisy | 2585659 B | 3892553 B | 895.8 B ±149% (range) ⚠noisy | 41064 B ±2% (range) | 39660 B |
| json / 1MiB / 1000 conns | 6371 B ±32% (range) ⚠noisy | 235879 B ±1% (range) [1/3 reps filtered] ⚠noisy | 5810621 B [1/3 reps filtered] | 6641 B ±7% (range) [1/3 reps filtered] ⚠noisy | 2320958 B | 2433687 B [1/3 reps filtered] | 10101 B ±100% (range) ⚠noisy | 35274 B [1/3 reps filtered] ⚠noisy | 35130 B [1/3 reps filtered] ⚠noisy |
| prose / 1MiB / 1000 conns | 2245 B ±4% (range) [1/3 reps filtered] ⚠noisy | 88915 B ±17% (range) ⚠noisy | 4889191 B | 4364 B ±85% (range) ⚠noisy | 2321048 B [1/3 reps filtered] | 2376489 B | 8557 B ±98% (range) ⚠noisy | 43586 B ±2% (range) | 39737 B ±2% (range) [1/3 reps filtered] ⚠noisy |
| random / 1MiB / 1000 conns | 8630 B ±66% (range) ⚠noisy | 502393 B ±3% (range) [1/3 reps filtered] ⚠noisy | 11190430 B | 11007 B ±26% (range) ⚠noisy | 2329924 B [1/3 reps filtered] | 2711713 B | 8042 B ±22% (range) [1/3 reps filtered] ⚠noisy | 39427 B ±2% (range) | 36910 B [1/3 reps filtered] |

> Deflate figures measure the total configured WebSocket stack. Rows compare the same codec/version, level, window, context-takeover policy and client. The codec is the configured compressor. Thresholds 0B and 1B are equivalent for these nonempty payloads. The policy for sending incompressible messages raw and the inbound decoder remain library-specific and are disclosed below. Different codecs and archives with unavailable settings occupy separate rows.

> The reported compression ratio is logical payload bytes divided by observed WebSocket wire bytes, including frame headers; it is not a standalone codec ratio. See each adapter's server and client settings in the footnotes.

## Footnotes & disclosed asymmetries

- Callback-delivery libraries (maws-engine, maws-engine-klauspost, nbio, fib, gws) hand the server code a read buffer they reuse across messages, which favours them on server b/op and allocs/op. What a pull-based library costs there follows its read path rather than its group - a freshly allocated message per read, a caller-supplied buffer, or a stream copied through the library's own. Callback delivery is not how this report groups: gws hands messages to a callback but still blocks one goroutine per connection, so it ranks with the goroutine per conn peers.
- Latency ranks on client-observed application RTT p99, from WriteMessage start to ReadMessage return. It includes client framing, masking, socket writes, transport, server work and client reads/scheduling. End-to-end latency starts at the intended send-grid time. Send-grid lag is measured separately; more than 1% of scheduled sends over 50 ms late invalidates the generator. Incomplete schedules and invalid or duplicate echoes cannot supply ranked measurements.
- Echo load method: gorilla:baseline.
- coder - server: compress/flate go1.27.4, level 1, threshold 1B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec; client gorilla: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec
- coder-stream - server: compress/flate go1.27.4, level 1, threshold 1B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec; client gorilla: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec
- 4 cells - server: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec; client gorilla: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec (per-cell counts in `raw.jsonl`)
- 3 cells - server: compress/flate go1.27.4, level 1, threshold 1B, window 15 bits, no context takeover, sends raw when compression is not smaller, inbound decoded by maws's built-in inflater; client gorilla: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec (per-cell counts in `raw.jsonl`)
- maws-engine uses http,1-listener,auto-workers,disabled-spin.
