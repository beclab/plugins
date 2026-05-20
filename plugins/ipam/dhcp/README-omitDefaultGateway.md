# dhcp IPAM: `omitDefaultGateway`

For a secondary interface (e.g. macvlan) that only needs LAN access: DHCP may still return a default gateway and steer the pod default route away from the primary interface.

Set in `ipam`:

```json
"ipam": {
  "type": "dhcp",
  "omitDefaultGateway": true
}
```

When `true`, the plugin keeps the leased address but does **not** set `Gateway` and drops `0.0.0.0/0` and `::/0` from `Routes`. Other routes stay. Omitted or `false` = same behavior as upstream dhcp.

`dhcp` and `dhcp daemon` must be the same binary at `/opt/cni/bin/dhcp`; restart `cni-dhcp.service` after replace.

## Build

From repo root (directory with `go.mod`):

```bash
./scripts/build-dhcp.sh
# GOARCH=arm64 BUILD_VERSION=v1.6.2-olares1 ./scripts/build-dhcp.sh
./bin/dhcp-linux-amd64 2>&1 | head -1
```

## Test

```bash
go test ./plugins/ipam/dhcp/ -run TestStripDefaultRoutes -count=1
```
