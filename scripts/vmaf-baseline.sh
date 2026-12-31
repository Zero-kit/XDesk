#!/usr/bin/env bash
# XDesk Phase 0 / Phase 1 Video Quality Guardrail (VMAF / SSIM / PSNR).
#
# Guardrail: same-bitrate VMAF drop must be <= 1.0 point against baseline.
#
# Usage:
#   # Compare an encoded clip against a reference clip:
#   bash scripts/vmaf-baseline.sh <reference.mp4|y4m> <encoded.mp4|h264> [--baseline baseline.json] [--max-drop 1.0]
#
#   # Generate a deterministic synthetic 1080p60 desktop/motion clip and encode baseline:
#   bash scripts/vmaf-baseline.sh --synthetic [output-dir]
set -euo pipefail

if ! command -v ffmpeg >/dev/null 2>&1; then
  echo "ffmpeg is required for VMAF/SSIM/PSNR evaluation." >&2
  exit 2
fi

if [[ "${1:-}" == "--synthetic" ]]; then
  OUT_DIR="${2:-/tmp/xdesk-vmaf-baseline}"
  mkdir -p "$OUT_DIR"
  REF="$OUT_DIR/ref_1080p60.mp4"
  echo "==> Generating deterministic 5s 1080p60 synthetic reference clip: $REF"
  ffmpeg -y -hide_banner -loglevel error \
    -f lavfi -i "testsrc2=size=1920x1080:rate=60:duration=5" \
    -c:v libx264 -preset ultrafast -crf 0 -pix_fmt yuv420p "$REF"

  for kbps in 2500 5000 8000 15000; do
    ENC="$OUT_DIR/enc_${kbps}k.mp4"
    echo "==> Encoding ${kbps}k low-latency H.264 sample: $ENC"
    ffmpeg -y -hide_banner -loglevel error -i "$REF" \
      -c:v libx264 -preset ultrafast -tune zerolatency -bf 0 \
      -g 600 -b:v "${kbps}k" -maxrate "${kbps}k" -bufsize "$((kbps/2))k" \
      -pix_fmt yuv420p "$ENC"
    bash "$0" "$REF" "$ENC"
  done
  exit 0
fi

if (( $# < 2 )); then
  echo "Usage: $0 <reference> <distorted> [--baseline baseline.json] [--max-drop 1.0]" >&2
  echo "       $0 --synthetic [output-dir]" >&2
  exit 2
fi

REF="$1"
DIST="$2"
shift 2

BASELINE=""
MAX_DROP="1.0"
while (( $# > 0 )); do
  case "$1" in
    --baseline) BASELINE="${2:?--baseline requires a JSON file}"; shift 2 ;;
    --max-drop) MAX_DROP="${2:?--max-drop requires a number}"; shift 2 ;;
    *) echo "Unknown argument: $1" >&2; exit 2 ;;
  esac
done

HAS_VMAF=0
if ffmpeg -hide_banner -filters 2>/dev/null | grep ' libvmaf ' >/dev/null; then
  HAS_VMAF=1
fi

if [[ -n "$BASELINE" && ( ! -r "$BASELINE" || "$HAS_VMAF" != 1 ) ]]; then
  echo "A readable baseline and FFmpeg with libvmaf are required for comparison." >&2
  exit 2
fi

# Decode both inputs once. Keep FFmpeg's SSIM All and PSNR average
# filters so existing baselines keep their original channel weighting.
VMAF_SCORE=""
filters="[0:v][1:v]ssim;[0:v][1:v]psnr"
if (( HAS_VMAF == 1 )); then
  VMAF_JSON="$(mktemp)"
  trap 'rm -f "$VMAF_JSON"' EXIT
  filters="[0:v]split=3[d1][d2][d3];[1:v]split=3[r1][r2][r3];"
  filters+="[d1][r1]ssim;[d2][r2]psnr;[d3][r3]libvmaf=log_fmt=json:log_path=${VMAF_JSON}:n_threads=4"
fi

if ! SSIM_PSNR_OUT="$(ffmpeg -hide_banner -nostats -i "$DIST" -i "$REF" \
  -lavfi "$filters" -f null - 2>&1)"; then
  printf '%s\n' "$SSIM_PSNR_OUT" >&2
  exit 1
fi
if (( HAS_VMAF == 1 )); then
  VMAF_SCORE="$(python3 -c 'import json,sys; print("%.3f" % json.load(open(sys.argv[1]))["pooled_metrics"]["vmaf"]["mean"])' "$VMAF_JSON")"
fi

SSIM_ALL="$(printf '%s\n' "$SSIM_PSNR_OUT" | sed -n 's/.*All:\([0-9.]*\).*/\1/p' | tail -n 1)"
PSNR_AVG="$(printf '%s\n' "$SSIM_PSNR_OUT" | sed -n 's/.*average:\([0-9.inf]*\).*/\1/p' | tail -n 1)"

if [[ -z "$SSIM_ALL" || -z "$PSNR_AVG" ]]; then
  echo "FFmpeg did not return both SSIM and PSNR." >&2
  exit 1
fi
echo "dist=$(basename "$DIST") vmaf=${VMAF_SCORE:-n/a} ssim=${SSIM_ALL:-n/a} psnr_db=${PSNR_AVG:-n/a}"

if [[ -n "$BASELINE" ]]; then
  python3 - "$BASELINE" "$VMAF_SCORE" "$MAX_DROP" <<'PY'
import json, math, sys
base_path, cur_vmaf, max_drop = sys.argv[1], float(sys.argv[2]), float(sys.argv[3])
base = json.load(open(base_path))
base_vmaf = float(base["vmaf"])
if not all(math.isfinite(n) for n in (cur_vmaf, base_vmaf, max_drop)) or max_drop < 0:
    sys.exit("Invalid VMAF score or threshold")
drop = base_vmaf - cur_vmaf
if drop > max_drop:
    print(f"FAIL: VMAF dropped by {drop:.3f} (baseline={base_vmaf:.3f}, current={cur_vmaf:.3f}, limit={max_drop:.3f})", file=sys.stderr)
    sys.exit(1)
print(f"PASS: VMAF delta={-drop:+.3f} (baseline={base_vmaf:.3f}, current={cur_vmaf:.3f}, limit=-{max_drop:.3f})")
PY
fi
