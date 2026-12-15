# Torrent migration end-to-end tests

`run.sh` starts two throwaway qBittorrent containers (`compose.yaml`), runs the `TestE2E*` tests of the `torrentmigration` package against them, and removes the containers and their data afterwards. It needs Docker and Go.

```bash
./run.sh                                   # qBittorrent 5.1.2 -> 5.1.2
QBT_DESTINATION_VERSION=4.6.7-1 ./run.sh   # 5.1.2 -> 4.6.7
```

The source must be qBittorrent 5.0 or later, because the tests create their torrents with its torrent creator.

The containers share no volume. DHT, LSD and PeX are off and there is no tracker, so the destination can only reach the source through the `source_peers` the test passes. The Web UIs listen on `127.0.0.1:18081` (source) and `127.0.0.1:18082` (destination) without authentication, so do not expose them.

The tests use random data and never touch real torrents:

- `TestE2EMigratePrivateTorrent`: a private torrent with a renamed file, a deselected file, a category, tags, share limits and a custom name moves to the destination. The test checks the configuration there, that the data on the destination disk is byte-identical, and that the source torrent and its files are gone.
- `TestE2EPartialDataAtDestinationIsLeftUntouched`: the destination path already holds a file whose first half matches. The migration stops with `destination_has_data`, the file is left byte-identical, and the source is untouched.
- `TestE2EStallThenCancelKeepsSource`: without `source_peers` the destination finds no peer. The migration fails with `stalled`, a cancel removes what it added on the destination, and the source keeps its torrent and files.

To run the tests against other instances, set `GARDARR_E2E_SOURCE_URL`, `GARDARR_E2E_DESTINATION_URL`, `GARDARR_E2E_SOURCE_DATA` and `GARDARR_E2E_DESTINATION_DATA` (host paths mounted as `/downloads` in each instance) and `GARDARR_E2E_SOURCE_PEER` (the source's BitTorrent `ip:port` as the destination sees it), then run `go test -run TestE2E ./internal/services/torrentmigration/`. The tests expect Web UI authentication to be bypassed for the test client.
