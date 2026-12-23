#!/usr/bin/env bash
set -euo pipefail

if [[ ${GITHUB_REF:-} != refs/tags/v* || $# == 0 ]]; then
    echo "::error::A version tag and at least one release asset are required." >&2
    exit 1
fi

for asset in "$@"; do
    if [[ ! -f "$asset" ]]; then
        echo "::error::Release asset missing: $asset" >&2
        exit 1
    fi
done

release=(--repo "$GITHUB_REPOSITORY" "$GITHUB_REF_NAME")
for ((attempt = 1; attempt <= 30; attempt++)); do
    if draft=$(gh release view "${release[@]}" --json isDraft --jq .isDraft); then
        if [[ "$draft" != true ]]; then
            echo "::error::Release $GITHUB_REF_NAME is already public." >&2
            exit 1
        fi
        gh release upload "${release[@]}" --clobber "$@"
        exit 0
    fi
    if ((attempt < 30)); then sleep 15; fi
done

echo "::error::Timed out waiting for the server workflow to create the draft for $GITHUB_REF_NAME." >&2
exit 1
