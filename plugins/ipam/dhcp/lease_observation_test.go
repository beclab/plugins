package main

import (
	"net"
	"testing"
)

func TestStableInstanceKeyUsesExplicitCNIArg(t *testing.T) {
	if got := stableInstanceKey("K8S_POD_NAME=pod;OLARES_INSTANCE_KEY=app-space/jellyfin", ""); got != "app-space/jellyfin" {
		t.Fatalf("stableInstanceKey() = %q", got)
	}
	if got := stableInstanceKey("K8S_POD_NAME=pod", ""); got != "unknown" {
		t.Fatalf("stableInstanceKey() fallback = %q", got)
	}
	if got := stableInstanceKey("", "02:00:00:00:00:01"); got != "mac/02:00:00:00:00:01" {
		t.Fatalf("stableInstanceKey() MAC fallback = %q", got)
	}
}

func TestRecordDHCPACKTracksPreviousIPByMAC(t *testing.T) {
	d := newDHCP(0, 0, 0)
	mac := "02:00:00:00:00:01"
	first := net.IPv4(192, 168, 1, 20)
	second := net.IPv4(192, 168, 1, 21)

	serverIP := net.IPv4(192, 168, 1, 1)
	d.recordDHCPACK(mac, "app-space/jellyfin", "container/net/eth0", first, serverIP)
	if got := d.observedIPs[mac]; !got.Equal(first) {
		t.Fatalf("first observed IP = %v, want %v", got, first)
	}
	d.recordDHCPACK(mac, "app-space/jellyfin", "container-recreated/net/eth0", second, serverIP)
	if got := d.observedIPs[mac]; !got.Equal(second) {
		t.Fatalf("second observed IP = %v, want %v", got, second)
	}
}
