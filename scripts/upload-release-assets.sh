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
draft_ok() {
    local draft
    draft=$(gh release view "${release[@]}" --json isDraft --jq .isDraft) || return 1
    if [[ "$draft" != true ]]; then
        echo "::error::Release $GITHUB_REF_NAME is already public." >&2
        exit 1
    fi
}

for ((attempt = 1; attempt <= 30; attempt++)); do
    if draft_ok; then break; fi
    if ((attempt < 30)); then sleep 15; fi
done

if ((attempt > 30)); then
    echo "::error::Timed out waiting for the server workflow to create the draft for $GITHUB_REF_NAME." >&2
    exit 1
fi

for asset in "$@"; do
    uploaded=false
    for ((attempt = 1; attempt <= 4; attempt++)); do
        # Recheck the draft before clobbering an asset. Keep completed files
        # out of retries when another asset in the same job fails.
        if draft_ok && gh release upload "${release[@]}" --clobber -- "$asset"; then
            uploaded=true
            break
        fi
        if ((attempt < 4)); then
            delay=$((5 << (attempt - 1)))
            echo "::warning::Upload attempt $attempt for $asset failed. Retrying in ${delay}s." >&2
            sleep "$delay"
        fi
    done
    if [[ "$uploaded" != true ]]; then
        echo "::error::Could not upload $asset to $GITHUB_REF_NAME after 4 attempts." >&2
        exit 1
    fi
done
