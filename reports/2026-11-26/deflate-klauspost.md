# maws-bench report

[All reports and export notes](README.md) · [HTML](deflate-klauspost.html) · [Data](data.zip)

| field | value |
|---|---|
| host | linux/amd64 (kernel 7.3.5) |
| os | NixOS 26.11 (Zokor) |
| go | go1.27.4 |
| preset | deflate-klauspost |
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
| generated | 2026-11-26T02:07:30Z |
| harness git sha | b8a2466c348c6da8719d872de4a2bf83bf1215ba |
| source github.com/null-enjoyer/maws | 1cc88c748cb0660be2fbcb5b1cda013cc61cacef (dirty), sha256 17e6e5629f7929ef06ab42b48168efe00d10e28ab0d545695d2ea6a9f237c2e5 |

## Preset

_The exact preset parameters this run was launched with (resolved from `presets.yml`)._

```yaml
deflate-klauspost:
  base_epoll: maws-engine-klauspost
  base_gpc: maws-conn-klauspost
  base_stream: maws-stream-klauspost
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
  libs: [ maws-conn-klauspost, maws-engine-klauspost, maws-stream-klauspost, gws, gobwas ]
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

The maws-bench harness measures 5 Go WebSocket libraries across 1 workload. The server and the load generator run as separate processes over loopback TCP; each cell is the median of repeated runs. When the load generator cannot sustain the offered rate the cell is load-limited and tagged accordingly (see the reading legend below).

Comparison groups:

- **event loop** (by concurrency model):
  - maws-engine-klauspost (baseline)
- **goroutine per conn** (by concurrency model):
  - maws-conn-klauspost (baseline)
  - gws
  - gobwas
- **streaming API** (by API style):
  - maws-stream-klauspost (baseline)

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
| Echo throughput | json / 4KiB / 100 conns | maws-engine-klauspost | maws-conn-klauspost -4% (gws) | maws-stream-klauspost |
| Echo throughput | prose / 4KiB / 100 conns | maws-engine-klauspost | maws-conn-klauspost -3% (gws) | maws-stream-klauspost |
| Echo throughput | random / 4KiB / 100 conns | maws-engine-klauspost | maws-conn-klauspost +29% (gws) | maws-stream-klauspost |
| Echo throughput | json / 4KiB / 1000 conns | maws-engine-klauspost | maws-conn-klauspost -5% (gws) | maws-stream-klauspost |
| Echo throughput | prose / 4KiB / 1000 conns | maws-engine-klauspost | maws-conn-klauspost -3% (gws) | maws-stream-klauspost |
| Echo throughput | random / 4KiB / 1000 conns | maws-engine-klauspost | maws-conn-klauspost +36% (gws) | maws-stream-klauspost |
| Echo throughput | json / 64KiB / 100 conns | maws-engine-klauspost | maws-conn-klauspost +6% (gws) | maws-stream-klauspost |
| Echo throughput | prose / 64KiB / 100 conns | maws-engine-klauspost | maws-conn-klauspost +6% (gws) | maws-stream-klauspost |
| Echo throughput | random / 64KiB / 100 conns | maws-engine-klauspost | maws-conn-klauspost +56% (gobwas) | maws-stream-klauspost |
| Echo throughput | json / 64KiB / 1000 conns | maws-engine-klauspost | maws-conn-klauspost +6% (gws) | maws-stream-klauspost |
| Echo throughput | prose / 64KiB / 1000 conns | maws-engine-klauspost | maws-conn-klauspost +4% (gws) | maws-stream-klauspost |
| Echo throughput | random / 64KiB / 1000 conns | maws-engine-klauspost | maws-conn-klauspost +71% (gws) | maws-stream-klauspost |
| Echo throughput | json / 1MiB / 100 conns | maws-engine-klauspost | maws-conn-klauspost +5% (gobwas) | maws-stream-klauspost |
| Echo throughput | prose / 1MiB / 100 conns | maws-engine-klauspost | maws-conn-klauspost +5% (gobwas) | maws-stream-klauspost |
| Echo throughput | random / 1MiB / 100 conns | maws-engine-klauspost | maws-conn-klauspost +43% (gobwas) | maws-stream-klauspost |
| Echo throughput | json / 1MiB / 1000 conns | maws-engine-klauspost | maws-conn-klauspost +6% (gobwas) | maws-stream-klauspost |
| Echo throughput | prose / 1MiB / 1000 conns | maws-engine-klauspost | maws-conn-klauspost +5% (gobwas) | maws-stream-klauspost |
| Echo throughput | random / 1MiB / 1000 conns | maws-engine-klauspost | maws-conn-klauspost +44% (gobwas) | maws-stream-klauspost |

## Echo throughput

_throughput MB/s (higher is better)._

- **event loop**:
  - maws-engine-klauspost
- **goroutine per conn**:
  - maws-conn-klauspost
  - gws
  - gobwas
- **streaming API**:
  - maws-stream-klauspost
- **All cells**:
  - gorilla:baseline
  - server keepalive disabled
  - deflate klauspost v1.20.4 level 1 threshold 1B window 15 no context takeover

| params | maws-engine-klauspost | maws-conn-klauspost | gws | gobwas | maws-stream-klauspost |
| --- | --- | --- | --- | --- | --- |
| json / 4KiB / 100 conns | **1229.6 MB/s** [1/3 reps filtered] | 1146.6 MB/s [1/3 reps filtered] | **1188.4 MB/s** | 1057.6 MB/s [1/3 reps filtered] | **1135.1 MB/s** |
| prose / 4KiB / 100 conns | **1345.8 MB/s** [1/3 reps filtered] | 1249.5 MB/s | **1290.3 MB/s** | 1140.8 MB/s | **1245.7 MB/s** |
| random / 4KiB / 100 conns | **2492.3 MB/s** [1/3 reps filtered] | **2072.7 MB/s** ±2% (range) | 1604.3 MB/s | 1575.7 MB/s | **2122.0 MB/s** [1/3 reps filtered] |
| json / 4KiB / 1000 conns | **1238.8 MB/s** [1/3 reps filtered] | 1157.3 MB/s ±1% (range) | **1220.8 MB/s** [1/3 reps filtered] | 864.9 MB/s | **1173.1 MB/s** [1/3 reps filtered] |
| prose / 4KiB / 1000 conns | **1342.9 MB/s** [1/3 reps filtered] | 1259.1 MB/s | **1299.4 MB/s** ±1% (range) | 1041.1 MB/s | **1259.1 MB/s** |
| random / 4KiB / 1000 conns | **2038.6 MB/s** ±2% (range) | **1822.6 MB/s** [1/3 reps filtered] | 1340.0 MB/s [1/3 reps filtered] | 1209.4 MB/s ±1% (range) | **1773.6 MB/s** ±2% (range) |
| json / 64KiB / 100 conns | **1699.4 MB/s** | **1653.2 MB/s** [1/3 reps filtered] | 1563.3 MB/s [1/3 reps filtered] | 1486.7 MB/s | **1636.1 MB/s** |
| prose / 64KiB / 100 conns | **2041.9 MB/s** | **1987.5 MB/s** | 1883.7 MB/s | 1844.0 MB/s [1/3 reps filtered] | **1961.2 MB/s** [1/3 reps filtered] |
| random / 64KiB / 100 conns | **3730.7 MB/s** ±3% (range) | **3387.6 MB/s** ±5% (range) | 2142.1 MB/s | 2169.6 MB/s [1/3 reps filtered] | **3378.2 MB/s** ±2% (range) |
| json / 64KiB / 1000 conns | **1918.3 MB/s** [1/3 reps filtered] | **1854.8 MB/s** [1/3 reps filtered] | 1747.6 MB/s | 1618.9 MB/s [1/3 reps filtered] | **1838.4 MB/s** |
| prose / 64KiB / 1000 conns | **2268.9 MB/s** | **2176.7 MB/s** [1/3 reps filtered] | 2090.7 MB/s | 2009.6 MB/s | **2170.7 MB/s** |
| random / 64KiB / 1000 conns | **4100.4 MB/s** ±2% (range) | **3658.4 MB/s** ±2% (range) | 2143.1 MB/s [1/3 reps filtered] | 2081.3 MB/s | **3650.1 MB/s** |
| json / 1MiB / 100 conns | **1897.7 MB/s** [1/3 reps filtered] | **1887.8 MB/s** | 1542.8 MB/s [1/3 reps filtered] | 1797.6 MB/s | **1883.2 MB/s** |
| prose / 1MiB / 100 conns | **2255.1 MB/s** | **2244.7 MB/s** | 1817.2 MB/s | 2138.0 MB/s | **2239.2 MB/s** [1/3 reps filtered] |
| random / 1MiB / 100 conns | **2877.6 MB/s** | **2872.7 MB/s** | 1172.0 MB/s | 2003.1 MB/s | **2932.9 MB/s** |
| json / 1MiB / 1000 conns | **1798.3 MB/s** | **1801.1 MB/s** | 1433.8 MB/s | 1694.1 MB/s | **1794.1 MB/s** ±1% (range) |
| prose / 1MiB / 1000 conns | **2173.0 MB/s** | **2169.5 MB/s** | 1728.2 MB/s [1/3 reps filtered] | 2072.7 MB/s | **2166.7 MB/s** |
| random / 1MiB / 1000 conns | **2521.8 MB/s** [1/3 reps filtered] | **2574.3 MB/s** | 1026.7 MB/s [1/3 reps filtered] | 1793.4 MB/s ±4% (range) | **2606.8 MB/s** |

_round-trip (mean) (lower is better)._

| params | maws-engine-klauspost | maws-conn-klauspost | gws | gobwas | maws-stream-klauspost |
| --- | --- | --- | --- | --- | --- |
| json / 4KiB / 100 conns | **333.1µs** [1/3 reps filtered] | 357.2µs [1/3 reps filtered] | **344.7µs** | 387.3µs [1/3 reps filtered] | **360.9µs** |
| prose / 4KiB / 100 conns | **304.4µs** [1/3 reps filtered] | 327.8µs | **317.4µs** | 359.0µs | **328.8µs** |
| random / 4KiB / 100 conns | **164.3µs** [1/3 reps filtered] | **197.6µs** ±2% (range) | 255.3µs | 260.0µs | **193.0µs** [1/3 reps filtered] |
| json / 4KiB / 1000 conns | **3.306ms** [1/3 reps filtered] | 3.539ms ±1% (range) | **3.355ms** [1/3 reps filtered] | 4.736ms | **3.492ms** [1/3 reps filtered] |
| prose / 4KiB / 1000 conns | **3.050ms** [1/3 reps filtered] | 3.253ms | **3.152ms** ±1% (range) | 3.934ms | **3.253ms** |
| random / 4KiB / 1000 conns | **2.009ms** ±2% (range) | **2.247ms** [1/3 reps filtered] | 3.057ms [1/3 reps filtered] | 3.387ms ±1% (range) | **2.309ms** ±2% (range) |
| json / 64KiB / 100 conns | **3.856ms** | **3.964ms** [1/3 reps filtered] | 4.192ms [1/3 reps filtered] | 4.408ms | **4.006ms** |
| prose / 64KiB / 100 conns | **3.210ms** | **3.297ms** | 3.479ms | 3.554ms [1/3 reps filtered] | **3.342ms** [1/3 reps filtered] |
| random / 64KiB / 100 conns | **1.757ms** ±3% (range) | **1.935ms** ±5% (range) | 3.059ms | 3.021ms [1/3 reps filtered] | **1.940ms** ±2% (range) |
| json / 64KiB / 1000 conns | **34.16ms** [1/3 reps filtered] | **35.33ms** [1/3 reps filtered] | 37.50ms | 40.48ms [1/3 reps filtered] | **35.65ms** |
| prose / 64KiB / 1000 conns | **28.88ms** | **30.11ms** [1/3 reps filtered] | 31.35ms | 32.61ms | **30.19ms** |
| random / 64KiB / 1000 conns | **15.98ms** ±2% (range) | **17.91ms** ±2% (range) | 30.58ms [1/3 reps filtered] | 31.49ms | **17.95ms** |
| json / 1MiB / 100 conns | **55.25ms** [1/3 reps filtered] | **55.55ms** | 67.97ms [1/3 reps filtered] | 58.33ms | **55.68ms** |
| prose / 1MiB / 100 conns | **46.50ms** | **46.71ms** | 57.70ms | 49.04ms | **46.83ms** [1/3 reps filtered] |
| random / 1MiB / 100 conns | **36.44ms** | **36.50ms** | 89.47ms | 52.35ms | **35.75ms** |
| json / 1MiB / 1000 conns | **583.09ms** | **582.19ms** | 731.35ms | 618.94ms | **584.45ms** ±1% (range) |
| prose / 1MiB / 1000 conns | **482.55ms** | **483.33ms** | 606.73ms [1/3 reps filtered] | 505.90ms | **483.95ms** |
| random / 1MiB / 1000 conns | **415.80ms** [1/3 reps filtered] | **407.33ms** | 1021.28ms [1/3 reps filtered] | 584.68ms ±4% (range) | **402.25ms** |

_server allocs/op (lower is better)._

| params | maws-engine-klauspost | maws-conn-klauspost | gws | gobwas | maws-stream-klauspost |
| --- | --- | --- | --- | --- | --- |
| json / 4KiB / 100 conns | **0.002129** [1/3 reps filtered] | **0.002051** ±5% (range) | 1.002 | 6.002 [1/3 reps filtered] | **2.002** [1/3 reps filtered] |
| prose / 4KiB / 100 conns | **0.001975** ±2% (range) | **0.001819** ±5% (range) | 1.002 | 5.002 | **2.002** |
| random / 4KiB / 100 conns | **0.001153** ±4% (range) | **0.001293** ±4% (range) | 4.055 | 10.00 | **2.002** |
| json / 4KiB / 1000 conns | **0.002163** [1/3 reps filtered] | **0.004377** ±4% (range) | 1.002 | 6.003 | **2.005** |
| prose / 4KiB / 1000 conns | **0.001983** | 0.004196 ±34% (range) ⚠noisy | 1.002 | 5.002 [1/3 reps filtered] | **2.006** |
| random / 4KiB / 1000 conns | **0.001370** ±2% (range) | 0.002718 ±19% (range) ⚠noisy | 4.046 | 10.00 | **2.004** |
| json / 64KiB / 100 conns | **0.02396** ±1% (range) | **0.01677** [1/3 reps filtered] | 6.259 | 15.02 [1/3 reps filtered] | **2.017** |
| prose / 64KiB / 100 conns | **0.02015** [1/3 reps filtered] | **0.01381** | 5.139 | 14.02 | **2.014** |
| random / 64KiB / 100 conns | **0.01113** [1/3 reps filtered] | **0.008468** [1/3 reps filtered] | 8.612 | 17.02 | **2.008** [1/3 reps filtered] |
| json / 64KiB / 1000 conns | **0.02127** | **0.01671** ±3% (range) | 6.214 | 15.02 | **2.017** |
| prose / 64KiB / 1000 conns | **0.01812** | **0.01443** ±2% (range) | 5.118 [1/3 reps filtered] | 14.02 [1/3 reps filtered] | **2.014** |
| random / 64KiB / 1000 conns | **0.01016** ±1% (range) | 0.008833 ±7% (range) ⚠noisy | 8.432 | 17.01 | **2.009** [1/3 reps filtered] |
| json / 1MiB / 100 conns | **0.3343** [1/3 reps filtered] | **0.2321** ±3% (range) | 30.08 | 21.24 | **2.234** |
| prose / 1MiB / 100 conns | **0.2821** ±2% (range) | **0.2021** [1/3 reps filtered] | 29.49 | 20.20 [1/3 reps filtered] | **2.207** [1/3 reps filtered] |
| random / 1MiB / 100 conns | **0.2218** ±1% (range) | **0.1529** ±2% (range) | 32.68 | 25.23 [1/3 reps filtered] | **2.148** |
| json / 1MiB / 1000 conns | **0.3298** [1/3 reps filtered] | **0.2507** ±2% (range) | 28.77 [1/3 reps filtered] | 21.24 | **2.265** [1/3 reps filtered] |
| prose / 1MiB / 1000 conns | 0.2891 ±8% (range) ⚠noisy | 0.2235 ±5% (range) ⚠noisy | 28.18 | 20.27 | **2.276** |
| random / 1MiB / 1000 conns | **0.2499** | **0.1846** ±5% (range) | 31.84 [1/3 reps filtered] | 25.24 [1/3 reps filtered] | **2.182** |

_server B/op (lower is better)._

| params | maws-engine-klauspost | maws-conn-klauspost | gws | gobwas | maws-stream-klauspost |
| --- | --- | --- | --- | --- | --- |
| json / 4KiB / 100 conns | 1.178 B ±2% (range) [1/3 reps filtered] ⚠noisy | 0.3406 B ±5% (range) [1/3 reps filtered] ⚠noisy | 16.34 B | 3280 B [1/3 reps filtered] | **34.31 B** [1/3 reps filtered] |
| prose / 4KiB / 100 conns | 1.070 B ±79% (range) ⚠noisy | 0.2624 B ±9% (range) [1/3 reps filtered] ⚠noisy | 16.28 B [1/3 reps filtered] | 2320 B | 32.37 B [1/3 reps filtered] ⚠noisy |
| random / 4KiB / 100 conns | 1.045 B ±46% (range) ⚠noisy | 0.2546 B ±28% (range) [1/3 reps filtered] ⚠noisy | 12382 B | 11152 B | **33.77 B** ±4% (range) |
| json / 4KiB / 1000 conns | **1.163 B** ±1% (range) | 75.53 B ±18% (range) ⚠noisy | 17.20 B ±7% (range) ⚠noisy | 3280 B | 122.9 B ±31% (range) ⚠noisy |
| prose / 4KiB / 1000 conns | 1.056 B [1/3 reps filtered] ⚠noisy | 95.92 B ±45% (range) ⚠noisy | **17.16 B** [1/3 reps filtered] | 2320 B | 148.3 B [1/3 reps filtered] ⚠noisy |
| random / 4KiB / 1000 conns | 1.252 B [1/3 reps filtered] ⚠noisy | 18.65 B ±10% (range) [1/3 reps filtered] ⚠noisy | 12382 B | 11152 B | 68.36 B ±8% (range) ⚠noisy |
| json / 64KiB / 100 conns | 35.22 B ±3% (range) [1/3 reps filtered] ⚠noisy | 2.471 B ±9% (range) [1/3 reps filtered] ⚠noisy | 62586 B | 53395 B [1/3 reps filtered] | 34.30 B [1/3 reps filtered] ⚠noisy |
| prose / 64KiB / 100 conns | 2.591 B ±8% (range) [1/3 reps filtered] ⚠noisy | 2.995 B [1/3 reps filtered] ⚠noisy | 29226 B | 37778 B | **34.59 B** ±2% (range) |
| random / 64KiB / 100 conns | 2.676 B ±5% (range) [1/3 reps filtered] ⚠noisy | 5.296 B [1/3 reps filtered] ⚠noisy | 258542 B | 146322 B | 33.24 B [1/3 reps filtered] ⚠noisy |
| json / 64KiB / 1000 conns | 3.039 B ±9% (range) [1/3 reps filtered] ⚠noisy | 2.125 B [1/3 reps filtered] ⚠noisy | 62472 B | 53394 B | **34.11 B** [1/3 reps filtered] |
| prose / 64KiB / 1000 conns | 2.555 B ±10% (range) [1/3 reps filtered] ⚠noisy | 5.011 B ±3% (range) [1/3 reps filtered] ⚠noisy | 29203 B | 37778 B | **34.48 B** ±3% (range) |
| random / 64KiB / 1000 conns | 7.988 B ±30% (range) ⚠noisy | 1.052 B ±6% (range) [1/3 reps filtered] ⚠noisy | 258549 B | 146322 B | 37.43 B ±21% (range) ⚠noisy |
| json / 1MiB / 100 conns | 1267 B ±25% (range) ⚠noisy | 1299 B ±9% (range) [1/3 reps filtered] ⚠noisy | 6300922 B [1/3 reps filtered] | 711602 B [1/3 reps filtered] | 1826 B ±2% (range) [1/3 reps filtered] ⚠noisy |
| prose / 1MiB / 100 conns | 432.8 B ±19% (range) [1/3 reps filtered] ⚠noisy | 868.5 B ±59% (range) ⚠noisy | 5776822 B | 498604 B [1/3 reps filtered] | 2104 B ±78% (range) ⚠noisy |
| random / 1MiB / 100 conns | 1329 B ±24% (range) ⚠noisy | 1727 B ±48% (range) ⚠noisy | 11550438 B | 2236206 B [1/3 reps filtered] | 1139 B ±12% (range) ⚠noisy |
| json / 1MiB / 1000 conns | 6289 B [1/3 reps filtered] ⚠noisy | 6204 B ±16% (range) ⚠noisy | 6298201 B [1/3 reps filtered] | 711601 B [1/3 reps filtered] | 9376 B ±22% (range) [1/3 reps filtered] ⚠noisy |
| prose / 1MiB / 1000 conns | 4304 B ±63% (range) ⚠noisy | 3540 B ±25% (range) ⚠noisy | 5774044 B [1/3 reps filtered] | 498608 B | 13455 B ±35% (range) ⚠noisy |
| random / 1MiB / 1000 conns | 13609 B ±17% (range) ⚠noisy | 17945 B [1/3 reps filtered] ⚠noisy | 11549376 B [1/3 reps filtered] | 2236212 B | **16771 B** ±1% (range) |

> Deflate figures measure the total configured WebSocket stack. Rows compare the same codec/version, level, window, context-takeover policy and client. The codec is the configured compressor. Thresholds 0B and 1B are equivalent for these nonempty payloads. The policy for sending incompressible messages raw and the inbound decoder remain library-specific and are disclosed below. Different codecs and archives with unavailable settings occupy separate rows.

> The reported compression ratio is logical payload bytes divided by observed WebSocket wire bytes, including frame headers; it is not a standalone codec ratio. See each adapter's server and client settings in the footnotes.

## Footnotes & disclosed asymmetries

- Callback-delivery libraries (maws-engine, maws-engine-klauspost, nbio, fib, gws) hand the server code a read buffer they reuse across messages, which favours them on server b/op and allocs/op. What a pull-based library costs there follows its read path rather than its group - a freshly allocated message per read, a caller-supplied buffer, or a stream copied through the library's own. Callback delivery is not how this report groups: gws hands messages to a callback but still blocks one goroutine per connection, so it ranks with the goroutine per conn peers.
- Latency ranks on client-observed application RTT p99, from WriteMessage start to ReadMessage return. It includes client framing, masking, socket writes, transport, server work and client reads/scheduling. End-to-end latency starts at the intended send-grid time. Send-grid lag is measured separately; more than 1% of scheduled sends over 50 ms late invalidates the generator. Incomplete schedules and invalid or duplicate echoes cannot supply ranked measurements.
- Echo load method: gorilla:baseline.
- gobwas - server: github.com/klauspost/compress/flate v1.20.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec; client gorilla: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec
- gws - server: github.com/klauspost/compress/flate v1.20.4, level 1, threshold 1B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec; client gorilla: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec
- 3 cells - server: github.com/klauspost/compress/flate v1.20.4, level 1, threshold 1B, window 15 bits, no context takeover, sends raw when compression is not smaller, inbound decoded by maws's built-in inflater; client gorilla: compress/flate go1.27.4, level 1, threshold 0B, window 15 bits, no context takeover, compresses eligible messages even when output grows, inbound decoded by the same codec (per-cell counts in `raw.jsonl`)
- maws-engine-klauspost uses http,1-listener,auto-workers,disabled-spin.
