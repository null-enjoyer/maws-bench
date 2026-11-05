# Preset reference

Use [the run guide](README.md) to choose and inspect a run. Inspect catalog entries with
`./bench presets` and `./bench presets NAME`; use `./bench run -h` for flags and provider keys.
Parsing and validation live in [presets.go](presets.go), expansion in [matrix.go](matrix.go).

## Schema

A catalog has top-level `presets:` and/or `colors:` maps. Each named preset sets run-level
`reps`, `duration`, `warmup`, optional `libs`, group baselines and a nested `workloads:` map.
A workload runs only when its key is present; omitted axes use defaults. Bare `bench run` uses smoke.

```yaml
colors:
  gws: "#3b82f6"
presets:
  my-run:
    reps: 5
    duration: 3s
    warmup: 500ms
    libs: [maws-engine, gws]
    base_epoll: maws-engine
    base_gpc: gws
    workloads:
      echo:
        message-size: [1KiB, 64KiB]
        connections: [32]
        payload: [random]
        compression: [raw]
      broadcast:
        duration: 10s
        cells:
          - {message-size: 1KiB, connections: 1000, rate: 100}
```

Axes are YAML lists even for one value. Exceptions: `rate` is a scalar messages/s or a
per-size map such as `{1KiB: 50000, 64KiB: 12500}`; `pacing` and `max-inflight-bytes` are scalars.
A per-size rate map requires an explicit size list, covers it exactly and uses positive rates.
`libs` accepts a provider-key list or scalar `all`; omission also means all providers.
Sizes accept `B`/`KiB`/`MiB`/`GiB`; durations use Go strings such as `3s` or `500ms`.

| workload | supported axes beyond `connections` |
|---|---|
| `echo` | `message-size`, `payload`, `compression`, `max-inflight-bytes` |
| `broadcast` | `message-size`, `rate`, `payload`, `compression` |
| `latency` | `message-size`, `rate`, `pacing`, `payload`, `compression` |
| `idle`, `churn` | none |

Every workload also accepts `reps`, `duration` and `cells`. Unsupported axes are load-time errors.
Echo is closed-loop and has no rate. Latency pacing is `spread` (default) or synchronized `batch`.
Payloads: `random`, `json`, `prose`, `html`, `precompressed`, `ramp`. Compression: `raw`, `deflate`.
Echo `max-inflight-bytes` turns over-budget size x connections points into annotated skips;
zero means unbounded. Capabilities also exclude unsupported cells, preserving explicit rows.

| workload | omitted-axis defaults |
|---|---|
| `echo` | 64KiB, random, raw; size-adaptive connections |
| `broadcast` | 256B, 1,000 connections, 100 publishes/s, random, raw |
| `latency` | 64KiB, 32 connections, 10,000 messages/s, spread, random, raw |
| `idle` | 10,000 connections |
| `churn` | 64 concurrent workers |

Echo's adaptive connections are 32 through 1MiB, 4 through 64MiB, 2 through 128MiB, then 1.
An explicit `connections` axis or `--conns` replaces that adaptation.

## Cells and timing

Axes form a cross-product. `cells` instead enumerates points using `message-size`, `connections`
and (broadcast/latency only) `rate`; idle/churn cells accept only `connections`.
`payload` and `compression` remain workload-level lists, crossed over every point, and the echo
budget still applies. Unset point fields use workload defaults; an omitted cell rate first inherits
the workload's scalar rate. `cells` cannot coexist with message-size/connections axes or a per-size
rate map. `--sizes`/`--conns` are rejected if any selected workload has explicit cells.

Workload `reps`/`duration` override run-level values. Positive CLI `--reps`/`--duration` override
both levels; zero retains preset timing. Idle is the exception: its memory-settle hold is 2s,
changed only by workload-level `duration`, never by run-level duration or CLI `--duration`.
Warmup is run-level. See [measurement notes](README.md#measurement-notes) for comparison conditions.

## Discovery and CLI precedence

The binary starts with its embedded [presets.yml](presets.yml), then loads explicit `--presets FILE`
or, if absent, `presets.yml` in the current working directory. An external preset replaces the entire
same-name built-in entry; it does not merge individual fields. New names may be added.
Colors instead overlay per provider key, retaining other built-in colors.

CLI `--lib` replaces preset `libs`. `--workload` filters only present, registered workloads.
`--sizes`, `--conns`, `--payload`, `--compress` replace axes in every selected supporting workload;
unsupported workloads ignore those overrides. Thus `--sizes 1MiB` affects echo, broadcast and
latency together, but not idle/churn. `--pacing` overrides latency pacing. Restrict workloads first
when an override is intended for only one. Validation rejects misspelled preset fields and unknown
providers, payloads or compression values before measurement.

`./bench presets NAME` shares catalog discovery/resolution with `run`, but does not apply run CLI
measurement overrides. `preset.yml` archives the resolved input and baselines; `run.json` archives
the actual expanded plans after all overrides. Use the latter to reproduce an executed matrix.

## Baselines and colors

Each group that runs needs a present baseline: `base_epoll`, `base_gpc`, `base_stream`, overridden
by `--base-epoll`, `--base-gpc`, `--base-stream`. Groups are event-loop, goroutine-per-connection
and streaming API. Wrong-group libraries are rejected; missing/filtered-out references fail before
measurement. Omit baseline fields only for absent groups. See [maws-vs-gws.yml](maws-vs-gws.yml).

Effective baselines persist in `preset.yml` for rerender. Saved results without baselines for known
providers need explicit `--base-*` report flags. If every provider is unknown to current groups,
there is no Results section or baseline: all figures stay absolute and unused legend entries vanish.
`--values relative|absolute` is not persisted; each render defaults to relative.

Global `colors` keys must name registered providers and values must be `#rrggbb`. Unconfigured
providers use gray `#94a3b8`. Colors may repeat across separate group panels: backend streaming
variants share family colors; default maws uses red and optional klauspost uses darker red.
The palette is not archived. `./bench report --presets ./mine.yml results/<dir>` rereads it and
recolors bars, swatches and table headers while retaining the saved measurement baselines.
