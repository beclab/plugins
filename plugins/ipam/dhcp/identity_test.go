package main

import (
	"bytes"
	"encoding/json"
	"net"
	"testing"

	dhcp4 "github.com/insomniacslk/dhcp/dhcpv4"
)

func TestResolveIdentityPrefersNetconfArgsThenCNIArgsThenLegacy(t *testing.T) {
	conf := &NetConf{Args: &NetConfArgs{CNI: map[string]string{cniArgOlaresMAC: "02:af:0a:43:df:84"}}}
	id := resolveIdentity(conf, "MAC=02:97:93:a5:46:48;K8S_POD_NAME=x", "c1", "underlay", "net1")
	if !id.stableMAC || id.key != "olares-mac:02:af:0a:43:df:84" {
		t.Fatalf("args.cni must win: %+v", id)
	}
	want := []byte{0x01, 0x02, 0xaf, 0x0a, 0x43, 0xdf, 0x84}
	if !bytes.Equal(id.option, want) {
		t.Fatalf("option = %x, want %x", id.option, want)
	}
	if id.label() != "0102af0a43df84" {
		t.Fatalf("label = %q", id.label())
	}

	id = resolveIdentity(&NetConf{}, "K8S_POD_NAME=x;MAC=02:97:93:a5:46:48", "c1", "underlay", "net1")
	if !id.stableMAC || id.key != "olares-mac:02:97:93:a5:46:48" || len(id.option) != 7 || id.option[0] != 0x01 {
		t.Fatalf("CNI_ARGS MAC must be used: %+v", id)
	}

	id = resolveIdentity(&NetConf{}, "K8S_POD_NAME=x", "c1", "underlay", "net1")
	if id.stableMAC || id.key != generateClientID("c1", "underlay", "net1") || id.option[0] != 0x00 {
		t.Fatalf("legacy fallback expected: %+v", id)
	}
	if string(id.option[1:]) != id.key {
		t.Fatalf("legacy option must be 0x00 followed by the key")
	}
}

func TestResolveIdentityRejectsMalformedMAC(t *testing.T) {
	for _, bad := range []string{"MAC=", "MAC=zz:zz", "MAC=02:00:00:00:00:00:00:01"} {
		id := resolveIdentity(&NetConf{}, bad, "c1", "underlay", "net1")
		if id.stableMAC {
			t.Fatalf("%q must fall back to legacy identity", bad)
		}
	}
}

func TestSendReleaseTriState(t *testing.T) {
	cases := map[string]bool{
		`{"type":"dhcp"}`:                     true,
		`{"type":"dhcp","sendRelease":true}`:  true,
		`{"type":"dhcp","sendRelease":false}`: false,
	}
	for raw, want := range cases {
		var c IPAMConfig
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		if got := c.sendRelease(); got != want {
			t.Fatalf("%s: sendRelease() = %v, want %v", raw, got, want)
		}
	}
	var nilConf *IPAMConfig
	if !nilConf.sendRelease() {
		t.Fatal("nil IPAMConfig must keep upstream default")
	}
}

func TestStableMACIdentityOverridesProvidedClientIdentifier(t *testing.T) {
	provided := dhcp4.Option{Code: dhcp4.OptionClientIdentifier, Value: dhcp4.String("02:af:0a:43:df:84")}
	stable := resolveIdentity(&NetConf{}, "MAC=02:af:0a:43:df:84", "c1", "underlay", "net1")

	l := &DHCPLease{clientIDOption: stable.option, stableMAC: true, opts: []dhcp4.Option{provided}}
	pkt, err := dhcp4.New(l.identityModifiers()...)
	if err != nil {
		t.Fatal(err)
	}
	if got := pkt.Options.Get(dhcp4.OptionClientIdentifier); !bytes.Equal(got, stable.option) {
		t.Fatalf("stable-MAC identity must be applied last, got option 61 = %x", got)
	}

	legacy := resolveIdentity(&NetConf{}, "", "c1", "underlay", "net1")
	l = &DHCPLease{clientIDOption: legacy.option, opts: []dhcp4.Option{provided}}
	pkt, err = dhcp4.New(l.identityModifiers()...)
	if err != nil {
		t.Fatal(err)
	}
	if got := pkt.Options.Get(dhcp4.OptionClientIdentifier); !bytes.Equal(got, []byte("02:af:0a:43:df:84")) {
		t.Fatalf("legacy identity must keep upstream order (provide wins), got %x", got)
	}
}

func TestCheckDoesNotBlockWithoutReceiver(t *testing.T) {
	l := &DHCPLease{check: make(chan struct{})}
	done := make(chan struct{})
	go func() { l.Check(); close(done) }()
	select {
	case <-done:
	case <-timeAfter():
		t.Fatal("Check() blocked on an unbuffered channel with no receiver")
	}
}

func TestParseCNIArgs(t *testing.T) {
	got := parseCNIArgs("A=1;;=x;B=2=3;C")
	if got["A"] != "1" || got["B"] != "2=3" || len(got) != 2 {
		t.Fatalf("parseCNIArgs = %v", got)
	}
	if net.ParseIP("0.0.0.0") == nil {
		t.Fatal("sanity")
	}
}
