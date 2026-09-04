# dhcp IPAM: Olares additions

Two `ipam` fields this fork adds on top of the upstream dhcp plugin, both
opt-in on their own terms below. Separately, whenever the network selection
names a MAC (see “sendRelease”), the client identifier and lease ownership
already differ from upstream regardless of either field; there is no bare
“all fields omitted = identical to upstream” mode once a MAC is present.

## `omitDefaultGateway`

For a secondary interface (e.g. macvlan) that only needs LAN access: DHCP may still return a default gateway and steer the pod default route away from the primary interface.

Set in `ipam`:

```json
"ipam": {
  "type": "dhcp",
  "omitDefaultGateway": true
}
```

When `true`, the plugin keeps the leased address but does **not** set `Gateway` and drops `0.0.0.0/0` and `::/0` from `Routes`. Other routes stay. Omitted or `false` = same behavior as upstream dhcp.

## `sendRelease`

For a secondary interface whose address should survive the pod being recreated:
on CNI DEL the upstream plugin sends a DHCPRELEASE, which hands the address back
to the server pool, and the next request may well get a different one.

Set in `ipam`:

```json
"ipam": {
  "type": "dhcp",
  "sendRelease": false
}
```

The field is a tri-state. Omitted (`null`) or `true` keeps the upstream
behavior. `false` skips the DHCPRELEASE on DEL, so the binding stays alive on
the server until it expires and a re-created pod that presents the same client
identity gets the same address back. The lease goroutine is still stopped and
its netns-pinned OS thread still released; only the RELEASE packet is skipped.

The value is read when the lease is created and remembered on it, so a DEL
always follows the policy that was in effect for its own ADD, even if the
NetworkAttachmentDefinition changed in between.

This pairs with a stable DHCP client identifier: when the network selection
names a MAC (`args.cni.OLARES_MAC`, or `MAC=` in `CNI_ARGS`), option 61 is the
RFC 2132 section 9.14 type-1 form, `0x01` followed by that MAC, which stays the
same across pod generations. Without a MAC in the selection the plugin falls
back to the upstream per-container identifier.

## Notes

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
