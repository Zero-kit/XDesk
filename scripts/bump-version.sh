#!/usr/bin/env bash
set -euo pipefail
if [[ $# != 1 ]]; then
  echo "Usage: bash scripts/bump-version.sh <semver>" >&2
  exit 1
fi
exec python3 "$(dirname "$0")/sync-config.py" --version "$1"
