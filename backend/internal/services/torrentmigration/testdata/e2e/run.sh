#!/bin/sh
# Runs the torrent migration end-to-end tests against two throwaway
# qBittorrent containers (see README.md). Usage, from this directory:
#   ./run.sh                                   # 5.1.2 -> 5.1.2
#   QBT_DESTINATION_VERSION=4.6.7-1 ./run.sh   # 5.1.2 -> 4.6.7
set -eu

here=$(cd "$(dirname "$0")" && pwd)
work=$(mktemp -d)
export E2E_SOURCE_DATA="$work/source" E2E_DESTINATION_DATA="$work/destination"
mkdir -p "$E2E_SOURCE_DATA" "$E2E_DESTINATION_DATA"
chmod 777 "$E2E_SOURCE_DATA" "$E2E_DESTINATION_DATA"

cleanup() {
	docker compose -f "$here/compose.yaml" down --volumes >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT

docker compose -f "$here/compose.yaml" up -d --wait
for port in 18081 18082; do
	until curl -fsS "http://127.0.0.1:$port/api/v2/app/version" >/dev/null 2>&1; do sleep 1; done
done
source_ip=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' gardarr-migration-e2e-source-1)

cd "$here/../.."
GARDARR_E2E_SOURCE_URL=http://127.0.0.1:18081 \
GARDARR_E2E_DESTINATION_URL=http://127.0.0.1:18082 \
GARDARR_E2E_SOURCE_DATA="$E2E_SOURCE_DATA" \
GARDARR_E2E_DESTINATION_DATA="$E2E_DESTINATION_DATA" \
GARDARR_E2E_SOURCE_PEER="$source_ip:6881" \
	go test -run TestE2E -count=1 -v .
