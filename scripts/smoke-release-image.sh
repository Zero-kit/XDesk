#!/usr/bin/env bash
set -euo pipefail

image=${1:?Expected image digest reference}
version=${2:?Expected server version}
revision=${3:-${GITHUB_SHA:-}}
[[ "$image" =~ @sha256:[a-f0-9]{64}$ ]]

for platform in linux/amd64 linux/arm64; do
    docker pull --platform "$platform" "$image"
    container=$(docker run --detach --platform "$platform" \
        --mount type=volume,destination=/app/data "$image")
    trap 'docker rm -fv "$container" >/dev/null' EXIT
    deadline=$((SECONDS + 20))
    ready=false
    while (( SECONDS < deadline )); do
        if health=$(docker exec "$container" wget -qO- -T 1 http://127.0.0.1:8080/api/health) &&
            jq -e --arg version "$version" --arg revision "$revision" '($revision == "" or .revision == $revision) and (.build_sha256 | test("^[a-f0-9]{64}$")) and (.schema_version > 0) and .status == "ok" and .version == $version and (has("initialized") | not) and .registration_open == false' <<< "$health" >/dev/null &&
            docker exec "$container" test -s /app/data/xdesk.db &&
            docker exec "$container" /app/xdesk-server -healthcheck; then
            ready=true
            break
        fi
        sleep 1
    done
    if [[ "$ready" != true ]]; then
        docker logs "$container" 2>&1 | grep -vF '[setup]' || true
        echo "::error::Server $version did not start with a fresh SQLite database on $platform."
        exit 1
    fi
    docker rm -fv "$container" >/dev/null
    trap - EXIT
done
