# maws-bench report

_env.json not found - environment manifest unavailable._

## Preset

_The exact preset parameters this run was launched with (resolved from `presets.yml`)._

```yaml
preset: full
```

## Overview

The maws-bench harness measures 9 Go WebSocket libraries across 5 workloads. The server and the load generator run as separate processes over loopback TCP; each cell is the median of repeated runs. When the load generator cannot sustain the offered rate the cell is load-limited and tagged accordingly (see the reading legend below).

Comparison groups:

- **event loop** (by concurrency model) - maws-engine · nbio
- **goroutine per conn** (by concurrency model) - maws-conn · gorilla · coder · gws
- **streaming API** (by API style) - maws-stream · gorilla-stream · coder-stream

Workloads: Echo throughput · Broadcast fan-out · Latency under load · Idle connection memory · Connection churn.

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

_The metric each row states - Echo throughput: throughput MB/s (higher is better); Broadcast fan-out: delivery p99 at offered publish rate (lower is better); Latency under load: client-observed application RTT p99 (actual-send→receive) (lower is better); Idle connection memory: bytes/conn (lower is better); Connection churn: cycles/s (higher is better). Each cell names that group's baseline library and how far it stands from the rival in parentheses, read by the `+30%` row of the legend above; where there is no gap to state, the cell carries the cause instead. Descriptive only - the per-workload tables carry the spread, the full member list and the values behind these gaps._

| workload | params | event loop | goroutine per conn | streaming API |
| --- | --- | --- | --- | --- |
| Echo throughput | 1000 conns | maws-engine +27% (nbio) | maws-conn -40% (gws) | maws-stream -9% (gorilla-stream) |
| Echo throughput | 5000 conns | maws-engine | maws-conn -67% or worse (gws, floor) | - |
| Echo throughput | 10000 conns | - | maws-conn ~tie or worse (gws, floor) | - |
| Broadcast fan-out | 1000 conns | - | - | - |
| Broadcast fan-out | 5000 conns | load-limited | - | - |
| Latency under load |  / 0B | maws-engine | - | - |
| Idle connection memory | 10000 conns | maws-engine ⚠noisy | maws-conn (gorilla, bimodal) | - |
| Idle connection memory | 20000 conns | - | maws-conn (no gap: rounds to nothing at its column's ordinary precision) | - |
| Connection churn |  / 0B | maws-engine | - | - |

## Echo throughput

_throughput MB/s (higher is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine; goroutine per conn - maws-conn; streaming API - maws-stream); `--values absolute` shows the raw figures._

_Groups (best in each in **bold**): event loop - maws-engine · nbio; goroutine per conn - maws-conn · gorilla · coder · gws; streaming API - maws-stream · gorilla-stream · coder-stream; all cells raw._

| params | maws-engine | nbio | maws-conn | gorilla | coder | gws | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1000 conns | **x1.00** ±4% (range) | x0.79 ±6% (range) [1 filtered, n=3/5 reps] | x1.00 ±7% (range) | ✗ skip (no TLS) | ✗ fail (panic) | **x1.40** ±10% | x1.00 ±2% (range) | **x1.09** ±2% (range) | x0.83 ±3% (range) |
| 5000 conns | **x1.00** ±2% (range) | - | x1.00 ±7% (range) | - | - | **x1.67 (floor)** ±4% (range) | - | - | - |
| 10000 conns | - | - | **x1.00** ±3% (range) | x0.60 ±2% (range) | - | **x0.80 (floor)** ±1% (range) | - | - | - |

_round-trip (mean) (lower is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine); `--values absolute` shows the raw figures._

| params | maws-engine | nbio | maws-conn | gorilla | coder | gws | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1000 conns | **x1.00** ±2% (range) | - | - | ✗ skip (no TLS) | ✗ fail (panic) | - | - | - | - |
| 5000 conns | - | - | - | - | - | ~ client_bound | - | - | - |
| 10000 conns | - | - | - | - | - | ~ client_bound | - | - | - |

_server allocs/op (lower is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine); `--values absolute` shows the raw figures._

| params | maws-engine | nbio | maws-conn | gorilla | coder | gws | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1000 conns | **x1.00** ±3% (range) | - | - | ✗ skip (no TLS) | ✗ fail (panic) | - | - | - | - |
| 5000 conns | - | - | - | - | - | ~ client_bound | - | - | - |
| 10000 conns | - | - | - | - | - | ~ client_bound | - | - | - |

_server B/op (lower is better). Multiples of each group's baseline where one could anchor (streaming API - maws-stream), absolutes in event loop (maws-engine is below the measurement floor), goroutine per conn (maws-conn produced no value); `--values absolute` shows the raw figures._

| params | maws-engine | nbio | maws-conn | gorilla | coder | gws | maws-stream | gorilla-stream | coder-stream |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1000 conns | **≈0 B** [2/5 reps filtered] | - | - | ✗ skip (no TLS) | ✗ fail (panic) | 400000 B \| ≈0 B ⚠bimodal (3+2 reps) | **x1.00** ±3% (range) | x1.73 ±2% (range) | x1.24e+03 ±1% (range) |
| 5000 conns | - | - | - | - | - | ~ client_bound | - | - | - |
| 10000 conns | - | - | - | - | - | ~ client_bound | - | - | - |

## Broadcast fan-out

_delivery p99 at offered publish rate (lower is better)._

_Groups (best in each in **bold**): event loop - maws-engine · nbio; goroutine per conn - gws; all cells raw._

| params | maws-engine | nbio | gws |
| --- | --- | --- | --- |
| 1000 conns | - | - | - |
| 5000 conns | ~ client_bound | - | ▲ server_saturated (queue p99 4.1ms) |

_in-window deliveries/s (higher is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine); `--values absolute` shows the raw figures._

| params | maws-engine | nbio | gws |
| --- | --- | --- | --- |
| 1000 conns | **x1.00** ±1% (range) | x0.67 ±2% (range) | - |
| 5000 conns | **120.0k/s (floor)** ±2% (range) | - | ▲ server_saturated (queue p99 4.1ms) |

> Ranks delivery p99 at the same offered publish rate and subscriber population. In-window deliveries/s describes completed work during the publish window; deliveries completed during drain do not increase it. Complete delivery during drain alone does not establish sustainable throughput.

## Latency under load

_client-observed application RTT p99 (actual-send→receive) (lower is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine), absolutes in goroutine per conn (maws-conn did not run this table); `--values absolute` shows the raw figures._

_Groups (best in each in **bold**): event loop - maws-engine; goroutine per conn - gorilla · coder._

| params | maws-engine | gorilla | coder |
| --- | --- | --- | --- |
|  / 0B | **x1.00** ±2% (range) | **50.00µs (ceiling)** ±2% (range) | 30.00µs (under-load) ±3% (range) |

## Idle connection memory

_bytes/conn (lower is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine; goroutine per conn - maws-conn); `--values absolute` shows the raw figures._

_Groups (best in each in **bold**): event loop - maws-engine; goroutine per conn - maws-conn · gorilla; all cells raw._

| params | maws-engine | maws-conn | gorilla |
| --- | --- | --- | --- |
| 10000 conns | x1.00 ±4% (range) [1/5 reps filtered] ⚠noisy | **x1.00** | **5000 B \| 1000 B** ⚠bimodal (3+2 reps) |
| 20000 conns | - | **0.4000 B** ±1% (range) | 100.0 B ±1% (range) |

_goroutines/conn (lower is better). Absolutes in event loop (maws-engine measures 0), goroutine per conn (maws-conn measures 0) in either notation._

| params | maws-engine | maws-conn | gorilla |
| --- | --- | --- | --- |
| 10000 conns | **0.00** | **0.00** | **0.00** |
| 20000 conns | - | **0.00** | **0.00** |

> Caveat: bytes/conn is RSS-derived and THP/GOGC-sensitive. It compares libraries measured on one host in one run; no figure here is an absolute SLA.

> goroutines/conn is 0 for an event-loop runtime by construction: it is the win that model is for, not a measurement that failed.

## Connection churn

_cycles/s (higher is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine), absolutes in goroutine per conn (maws-conn did not run this table); `--values absolute` shows the raw figures._

_Groups (best in each in **bold**): event loop - maws-engine · nbio; goroutine per conn - gws._

| params | maws-engine | nbio | gws |
| --- | --- | --- | --- |
|  / 0B | **x1.00** ±2% (range) | ▲ server_saturated (queue p99 9.2ms) | **72.00k/s** ±3% (range) |

_allocs/op (lower is better). Multiples of each group's baseline where one could anchor (event loop - maws-engine); `--values absolute` shows the raw figures._

| params | maws-engine | nbio | gws |
| --- | --- | --- | --- |
|  / 0B | **x1.00** ±2% (range) | ▲ server_saturated (queue p99 9.2ms) | - |

> A cycle includes connect, upgrade, echo and local close.

## Footnotes & disclosed asymmetries

- Callback-delivery libraries (maws-engine, maws-engine-klauspost, nbio, fib, gws) hand the server code a read buffer they reuse across messages, which favours them on server b/op and allocs/op. What a pull-based library costs there follows its read path rather than its group - a freshly allocated message per read, a caller-supplied buffer, or a stream copied through the library's own. Callback delivery is not how this report groups: gws hands messages to a callback but still blocks one goroutine per connection, so it ranks with the goroutine per conn peers.
- Latency ranks on client-observed application RTT p99, from WriteMessage start to ReadMessage return. It includes client framing, masking, socket writes, transport, server work and client reads/scheduling. End-to-end latency starts at the intended send-grid time. Send-grid lag is measured separately; more than 1% of scheduled sends over 50 ms late invalidates the generator. Incomplete schedules and invalid or duplicate echoes cannot supply ranked measurements.
