#!/usr/bin/env bash
# XDesk streaming performance baseline & regression runner (Phase 0 / Phase 1).
# Usage:
#   bash scripts/stream-baseline.sh [--race] [--bench] [--netem-help]
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
RACE=0
BENCH=0

for arg in "$@"; do
  case "$arg" in
    --race) RACE=1 ;;
    --bench) BENCH=1 ;;
    --netem-help)
      cat <<'EOF'
XDesk Phase 0 Network Test Matrix
=================================
Enable stage latency & recovery logging on host, relay, and viewer:
  XDESK_RECOVERY_STATS=1

Compare Phase 1 long GOP (default 10s) vs baseline short GOP:
  XDESK_GOP_SECONDS=1  (baseline short GOP on Windows/macOS)
  XDESK_GOP_SECONDS=10 (Phase 1 default)
  XDESK_RECOVERY_BASELINE=1 (reverts GOP and recovery retry behavior to baseline)

Linux (tc netem) — replace <IFACE> with your test interface (e.g. eth0 / lo):
  # Clear existing rules:
  sudo tc qdisc del dev <IFACE> root 2>/dev/null || true
  # 1% packet loss:
  sudo tc qdisc replace dev <IFACE> root netem loss 1%
  # 5% packet loss:
  sudo tc qdisc replace dev <IFACE> root netem loss 5%
  # 100ms RTT (50ms each way) + 20ms jitter + 1% loss:
  sudo tc qdisc replace dev <IFACE> root netem delay 50ms 10ms distribution normal loss 1%

macOS (dnctl/pf) or Network Link Conditioner:
  # Prefer Xcode Additional Tools -> Network Link Conditioner presets, or:
  sudo dnctl pipe 1 config delay 50 plr 0.01
  sudo dnctl pipe 2 config delay 50 plr 0.05
  # Flush when done:
  sudo dnctl -q flush

Matrix dimensions:
  {direct QUIC, relay WS, WebRTC} x {lossless, 1% loss, 5% loss, 100ms RTT + jitter} x {Win, Mac, Linux, Web, Android}
EOF
      exit 0
      ;;
    *)
      echo "Unknown flag: $arg" >&2
      echo "Usage: $0 [--race] [--bench] [--netem-help]" >&2
      exit 2
      ;;
  esac
done

PKGS=(
  ./internal/stream/...
  ./internal/qstream/...
  ./internal/relay/...
  ./internal/endpointkey/...
  ./internal/relaywire/...
  ./internal/portforward/...
  ./internal/hostagent/...
  ./internal/viewer/...
)

cd "$ROOT/server"

TEST_FLAGS=(-count=1)
if (( RACE == 1 )); then
  TEST_FLAGS+=(-race)
fi

echo "==> Running XDesk streaming tests (${TEST_FLAGS[*]})"
go test "${TEST_FLAGS[@]}" "${PKGS[@]}"

if (( BENCH == 1 )); then
  echo "==> Running XDesk streaming benchmarks"
  go test -run='^$' -bench=. -benchmem "${PKGS[@]}"
fi

echo "==> Baseline run completed successfully"
