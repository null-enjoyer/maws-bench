# Presets

## Choose a preset

```sh
./bench presets
./bench presets smoke
./bench presets smoke > mine.yml
```

`--preset NAME` selects a run, defaulting to `smoke`. `--presets FILE` loads a catalog over the
built-in [presets.yml](presets.yml). Without that flag, `./presets.yml` is loaded if present.
External entries replace whole presets by name. Global `colors` merge by provider.

## CLI overrides

A catalog contains `presets:` and optional `colors:` maps. Each preset requires `reps`,
`duration` and `workloads`. CLI axes apply to all selected workloads that support them.

| CLI flag | YAML field | Scope / values |
|---|---|---|
| `--lib` | `libs` | provider list, replacing the preset selection |
| `--workload` | `workloads` | filters workloads already present in the preset |
| `--sizes` | `message-size` | echo, broadcast, latency |
| `--conns` | `connections` | all workloads, worker count for churn |
| `--payload` | `payload` | echo, broadcast, latency: `random`, `json`, `prose`, `html`, `precompressed`, `ramp` |
| `--compress` | `compression` | echo, broadcast, latency: `raw`, `deflate` |
| `--pacing` | `pacing` | latency: `spread`, `batch` |
| `--reps` | `reps` | repetitions per cell |
| `--duration` | `duration` | measured window, except idle |
| `--base-epoll` | `base_epoll` | event-loop baseline |
| `--base-gpc` | `base_gpc` | goroutine-per-connection baseline |
| `--base-stream` | `base_stream` | streaming-API baseline |

CLI lists are comma-separated. YAML axes and `libs` are lists, even for one value.
`libs: all` or omitted `libs` selects all providers. Sizes accept `B`, `KiB`, `MiB`, `GiB`.
Durations use Go notation such as `3s` or `500ms`.

Positive CLI `--reps` / `--duration` override workload settings, then preset settings.
Zero keeps the configured timing. Idle's settle hold defaults to 2s and is changed only by
`workloads.idle.duration`.

## YAML-only settings

These fields have no dedicated override flag in `bench run`.

| Field | Location | Meaning |
|---|---|---|
| `warmup` | preset | warmup for echo, broadcast and latency |
| `rate` | broadcast / latency workload | positive scalar or per-size map, e.g. `{1KiB: 50000, 64KiB: 12500}` |
| `max-inflight-bytes` | echo workload | skip cells whose size x connections exceeds the limit, `0` disables the limit |
| `cells` | workload | explicit points instead of the size/connection cross-product |
| `colors` | catalog | provider keys mapped to `#rrggbb` |

A rate map requires an explicit size list and exactly one positive rate per size.
CLI size overrides outside that map use the workload's default rate.
`cells` entries accept `connections`, plus `message-size` for echo/broadcast/latency and
`rate` for broadcast/latency. Omitted cell values use workload defaults, with cell rates
inheriting a workload's scalar rate first. Payload and compression lists cross every point.

`cells` cannot coexist with size/connection axes or a rate map. `--sizes` / `--conns` are rejected
when a selected workload uses `cells`. Unsupported YAML fields are errors.

## Defaults

These apply when the preset omits the corresponding workload fields.

| Workload | Defaults |
|---|---|
| `echo` | 64KiB, random, raw, size-adaptive connections |
| `broadcast` | 256B, 1,000 connections, 100 publishes/s, random, raw |
| `latency` | 64KiB, 32 connections, 10,000 messages/s, spread, random, raw |
| `idle` | 10,000 connections, 2s settle hold |
| `churn` | 64 concurrent workers |

Echo uses 32 connections through 1MiB, 4 through 64MiB, 2 through 128MiB, then 1.
An explicit connection count replaces this adaptation.

## Baselines and colors

Each active comparison group needs a baseline from its selected providers. When filtering
libraries, override any baseline that is no longer present. Baselines are saved in `preset.yml`.
Colors are read from the catalog on each render. Use `--values absolute` for absolute report values.

## Examples

Override the smoke preset for an echo comparison:

```sh
./bench run --preset smoke --lib maws-engine,gorilla --workload echo \
  --sizes 1KiB,64KiB --conns 32,256 --reps 3 --base-gpc gorilla
```

Save a broadcast catalog as `broadcast.yml`:

```yaml
presets:
  broadcast-points:
    libs: [maws-engine, nbio]
    base_epoll: maws-engine
    reps: 3
    duration: 10s
    warmup: 1s
    workloads:
      broadcast:
        cells:
          - {message-size: 1KiB, connections: 1000, rate: 100}
          - {message-size: 16KiB, connections: 10000, rate: 10}
```

```sh
./bench run --presets ./broadcast.yml --preset broadcast-points
```

See [README](README.md#results) for artifacts. `run.json` records the executed plans after overrides.
