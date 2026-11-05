#!/usr/bin/env bash
# Host tuning for headline/full loopback benchmarks: 250k idle connections,
# 10k concurrent churn clients and a 6 GiB echo in-flight limit.
# Values target a host with about 60 GiB of RAM and 32 logical CPUs.
#
# Settings reset on reboot.
#
# Usage: sudo ./host-setup.sh
set -euo pipefail

[ "$(id -u)" = 0 ] || { echo "run as root: sudo $0" >&2; exit 1; }

# set_sysctl writes key=val only when the current value differs (values with
# whitespace compare tab/space-insensitively)
set_sysctl() {
  local key=$1 val=$2 cur
  cur=$(sysctl -n "$key" 2>/dev/null | tr -s '\t ' ' ') || { echo "skip $key (absent)"; return 0; }
  if [ "$cur" = "$val" ]; then
    echo "ok   $key = $cur"
  else
    sysctl -w "$key=$val" >/dev/null
    echo "set  $key = $val (was $cur)"
  fi
}

# ensure_min raises key to val only when the current value is lower, so an
# already-generous kernel default (e.g. fs.file-max unlimited) is never reduced
ensure_min() {
  local key=$1 val=$2 cur
  cur=$(sysctl -n "$key" 2>/dev/null) || { echo "skip $key (absent)"; return 0; }
  if [ "$cur" -ge "$val" ]; then
    echo "ok   $key = $cur (>= $val)"
  else
    sysctl -w "$key=$val" >/dev/null
    echo "set  $key = $val (was $cur)"
  fi
}

# Widen the ephemeral-port range for concurrent dials and churn across
# loopback source addresses
set_sysctl net.ipv4.ip_local_port_range "1024 65535"

# fd headroom: serve and load each hold one fd per connection, so 250k idle
# needs ~250k fds per process. Preserve larger existing limits.
ensure_min fs.file-max 2000500
ensure_min fs.nr_open 2000500

# conntrack: churn floods flow entries faster than they expire (the harness
# drains between reps but sizes its estimate from nf_conntrack_max); absent
# module = skip
ensure_min net.netfilter.nf_conntrack_max 2000500

# tcp_mem thresholds provide 4/6/8 GiB on a 4 KiB-page host, with headroom
# for the 6 GiB echo in-flight limit
set_sysctl net.ipv4.tcp_mem "1048576 1572864 2097152"

# Bound per-socket autotuning at 4 MiB for high connection counts
set_sysctl net.ipv4.tcp_rmem "4096 131072 4194304"
set_sysctl net.ipv4.tcp_wmem "4096 16384 4194304"

# Keep setsockopt caps aligned with the TCP autotuning cap
ensure_min net.core.rmem_max 4194304
ensure_min net.core.wmem_max 4194304

# Accept queue headroom above the 10k-worker churn burst
ensure_min net.core.somaxconn 16384
ensure_min net.ipv4.tcp_max_syn_backlog 8192

# Per-CPU receive headroom for loopback traffic bursts
ensure_min net.core.netdev_max_backlog 65536

# Leave tcp_tw_reuse unchanged. Value 2 enables TIME_WAIT reuse on loopback.
echo "ok   net.ipv4.tcp_tw_reuse = $(sysctl -n net.ipv4.tcp_tw_reuse) (unchanged)"

# The per-process fd hard limit cannot be raised for your existing shell from
# here; bench raises its soft limit to the hard limit on startup, so only the
# hard limit matters
hard=$(runuser -u "${SUDO_USER:-root}" -- bash -c 'ulimit -Hn')
if [ "$hard" != unlimited ] && [ "$hard" -lt 600000 ]; then
  echo "warn nofile hard limit is $hard for ${SUDO_USER:-root}; 250k-conn cells need headroom:"
  echo "     sudo prlimit --nofile=2000500:2000500 --pid <bench-shell-pid>"
else
  echo "ok   nofile hard limit = $hard for ${SUDO_USER:-root}"
fi

echo "done - settings are runtime-only and reset on reboot"
