package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/containernetworking/cni/pkg/skel"
	current "github.com/containernetworking/cni/pkg/types/100"
	dhcp4 "github.com/insomniacslk/dhcp/dhcpv4"
	"github.com/insomniacslk/dhcp/dhcpv4/nclient4"
)

func timeAfter() <-chan time.Time { return time.After(2 * time.Second) }

const testMAC = "02:af:0a:43:df:84"

func testNetconf(sendRelease string) []byte {
	ipam := `"type":"dhcp"`
	if sendRelease != "" {
		ipam += `,"sendRelease":` + sendRelease
	}
	return []byte(`{"cniVersion":"0.3.1","name":"underlay","type":"macvlan","ipam":{` + ipam + `}}`)
}

func addArgs(containerID, netns, mac string, conf []byte) *skel.CmdArgs {
	cniArgs := "K8S_POD_NAME=p"
	if mac != "" {
		cniArgs += ";MAC=" + mac
	}
	return &skel.CmdArgs{ContainerID: containerID, Netns: netns, IfName: "net1", Args: cniArgs, StdinData: conf}
}

func fakeACK(ip string) *nclient4.Lease {
	ack, err := dhcp4.New(dhcp4.WithYourIP(net.ParseIP(ip).To4()), dhcp4.WithOption(dhcp4.OptSubnetMask(net.CIDRMask(24, 32))))
	if err != nil {
		panic(err)
	}
	return &nclient4.Lease{ACK: ack}
}

// fakeLease builds a DHCPLease that never started a goroutine, so Stop()
// returns immediately and its effect is observable through l.stopping.
func fakeLease(spec leaseSpec, ip string) *DHCPLease {
	ctx, cancel := context.WithCancel(context.Background())
	return &DHCPLease{
		clientID:       spec.identity.key,
		clientIDOption: spec.identity.option,
		stableMAC:      spec.identity.stableMAC,
		containerID:    spec.containerID,
		netns:          spec.netns,
		sendRelease:    spec.sendRelease,
		onExpire:       spec.onExpire,
		latestLease:    fakeACK(ip),
		stop:           make(chan struct{}),
		check:          make(chan struct{}),
		ctx:            ctx,
		cancelFunc:     cancel,
	}
}

func stopped(l *DHCPLease) bool { return atomic.LoadUint32(&l.stopping) == 1 }

type fakeAcquirer struct {
	d      *DHCP
	calls  int
	ips    []string
	fail   error
	leases []*DHCPLease
	// observe runs inside acquire so tests can assert the map state at that moment.
	observe func()
}

func (f *fakeAcquirer) acquire(spec leaseSpec) (*DHCPLease, error) {
	f.calls++
	if f.observe != nil {
		f.observe()
	}
	if f.fail != nil {
		return nil, f.fail
	}
	ip := f.ips[(f.calls-1)%len(f.ips)]
	l := fakeLease(spec, ip)
	f.leases = append(f.leases, l)
	return l, nil
}

func newTestDaemon(ips ...string) (*DHCP, *fakeAcquirer) {
	d := newDHCP(0, 0, 0)
	f := &fakeAcquirer{d: d, ips: ips}
	d.acquire = f.acquire
	return d, f
}

func mustAllocate(t *testing.T, d *DHCP, args *skel.CmdArgs) *current.Result {
	t.Helper()
	res := &current.Result{}
	if err := d.Allocate(args, res); err != nil {
		t.Fatalf("Allocate(%s): %v", args.ContainerID, err)
	}
	return res
}

func TestAllocateReusesLeaseForSameContainer(t *testing.T) {
	d, f := newTestDaemon("192.168.128.101")
	conf := testNetconf("false")
	r1 := mustAllocate(t, d, addArgs("c1", "/ns/1", testMAC, conf))
	r2 := mustAllocate(t, d, addArgs("c1", "/ns/1", testMAC, conf))
	if f.calls != 1 {
		t.Fatalf("acquire called %d times, want 1", f.calls)
	}
	if r1.IPs[0].Address.String() != r2.IPs[0].Address.String() {
		t.Fatal("re-entering container must get the same address")
	}
	if len(d.leases) != 1 || d.byContainer["c1"] != "olares-mac:"+testMAC {
		t.Fatalf("maps: leases=%v byContainer=%v", d.leases, d.byContainer)
	}
}

func TestAllocateNewGenerationAcquiresFirstThenReplacesThenStopsOld(t *testing.T) {
	d, f := newTestDaemon("192.168.128.101", "192.168.128.101")
	conf := testNetconf("false")
	mustAllocate(t, d, addArgs("c1", "/ns/1", testMAC, conf))
	l1 := f.leases[0]

	f.observe = func() {
		// At acquisition time the previous generation must still own the key
		// and must not have been stopped (never stop-then-acquire).
		if d.getLease("olares-mac:"+testMAC) != l1 || stopped(l1) {
			t.Fatalf("previous generation disturbed before the new lease was acquired")
		}
	}
	mustAllocate(t, d, addArgs("c2", "/ns/2", testMAC, conf))
	l2 := f.leases[1]

	if d.getLease("olares-mac:"+testMAC) != l2 {
		t.Fatal("new generation must own the key")
	}
	if !stopped(l1) {
		t.Fatal("previous generation must be stopped after replacement")
	}
	if stopped(l2) {
		t.Fatal("new generation must not be stopped")
	}
	if _, ok := d.byContainer["c1"]; ok {
		t.Fatal("container index must drop the replaced generation")
	}
	if d.byContainer["c2"] != "olares-mac:"+testMAC {
		t.Fatal("container index must point at the new generation")
	}
	if l1.sendRelease || l2.sendRelease {
		t.Fatal("sendRelease=false from the NAD must be captured on the lease")
	}
}

func TestAllocateFailureKeepsPreviousGeneration(t *testing.T) {
	d, f := newTestDaemon("192.168.128.101")
	conf := testNetconf("false")
	mustAllocate(t, d, addArgs("c1", "/ns/1", testMAC, conf))
	l1 := f.leases[0]

	f.fail = errors.New("no DHCP answer")
	if err := d.Allocate(addArgs("c2", "/ns/2", testMAC, conf), &current.Result{}); err == nil {
		t.Fatal("expected acquisition error")
	}
	if d.getLease("olares-mac:"+testMAC) != l1 || stopped(l1) {
		t.Fatal("a failed acquisition must leave the previous generation untouched")
	}
	if d.byContainer["c1"] != "olares-mac:"+testMAC {
		t.Fatal("container index must still point at the previous generation")
	}
}

func TestReleaseIgnoresLateDELFromReplacedGeneration(t *testing.T) {
	d, f := newTestDaemon("192.168.128.101", "192.168.128.101")
	conf := testNetconf("false")
	mustAllocate(t, d, addArgs("c1", "/ns/1", testMAC, conf))
	mustAllocate(t, d, addArgs("c2", "/ns/2", testMAC, conf))
	l2 := f.leases[1]

	// Late DEL for c1 arrives after c2 took over: it must not touch l2.
	if err := d.Release(addArgs("c1", "", "", conf), &struct{}{}); err != nil {
		t.Fatal(err)
	}
	if d.getLease("olares-mac:"+testMAC) != l2 || stopped(l2) {
		t.Fatal("late DEL must not kill the lease of the current generation")
	}

	// DEL for c2 without netns and without MAC in CNI_ARGS (as Multus does on
	// DEL) must still find the lease through the container index.
	if err := d.Release(addArgs("c2", "", "", conf), &struct{}{}); err != nil {
		t.Fatal(err)
	}
	if !stopped(l2) || d.getLease("olares-mac:"+testMAC) != nil || len(d.byContainer) != 0 {
		t.Fatalf("owner DEL must stop and clear: stopped=%v leases=%v idx=%v", stopped(l2), d.leases, d.byContainer)
	}
}

func TestReleaseUnknownContainerIsNoop(t *testing.T) {
	d, _ := newTestDaemon("192.168.128.101")
	if err := d.Release(addArgs("ghost", "", "", testNetconf("")), &struct{}{}); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseIndexedLeaseIgnoresUnparsableNetconf(t *testing.T) {
	d, f := newTestDaemon("192.168.128.101")
	mustAllocate(t, d, addArgs("c1", "/ns/1", testMAC, testNetconf("false")))
	l := f.leases[0]

	// A DEL whose netconf no longer parses must still release the lease this
	// daemon owns: the container index answers without the netconf. Returning
	// an error here would leave the lease and its goroutine behind for good,
	// because kubelet would keep retrying the same broken DEL.
	if err := d.Release(addArgs("c1", "", "", []byte("{not json")), &struct{}{}); err != nil {
		t.Fatalf("DEL with unparsable netconf must still release an indexed lease: %v", err)
	}
	if !stopped(l) || d.getLease("olares-mac:"+testMAC) != nil || len(d.byContainer) != 0 {
		t.Fatalf("lease not released: stopped=%v leases=%v idx=%v", stopped(l), d.leases, d.byContainer)
	}
}

func TestReleaseUnknownContainerStillRejectsUnparsableNetconf(t *testing.T) {
	d, _ := newTestDaemon("192.168.128.101")
	// Nothing is indexed for this container, so the identity has to come from
	// the netconf and an unparsable one is a real error.
	if err := d.Release(addArgs("ghost", "", "", []byte("{not json")), &struct{}{}); err == nil {
		t.Fatal("expected an error when the identity can only come from the netconf")
	}
}

func TestLegacyIdentityStaysPerGeneration(t *testing.T) {
	d, f := newTestDaemon("192.168.128.101", "192.168.128.102")
	conf := testNetconf("")
	mustAllocate(t, d, addArgs("c1", "/ns/1", "", conf))
	mustAllocate(t, d, addArgs("c2", "/ns/2", "", conf))
	if len(d.leases) != 2 || f.calls != 2 {
		t.Fatalf("legacy identities must not share a key: leases=%d calls=%d", len(d.leases), f.calls)
	}
	for _, l := range f.leases {
		if !l.sendRelease {
			t.Fatal("unset sendRelease must keep the upstream default (send)")
		}
		if l.stableMAC || l.clientIDOption[0] != 0x00 {
			t.Fatal("legacy lease must carry a type 0x00 client identifier")
		}
	}
	if stopped(f.leases[0]) {
		t.Fatal("distinct legacy keys must not replace each other")
	}
}

func TestExpireLeaseOnlyClearsOwner(t *testing.T) {
	d, f := newTestDaemon("192.168.128.101", "192.168.128.101")
	conf := testNetconf("false")
	mustAllocate(t, d, addArgs("c1", "/ns/1", testMAC, conf))
	mustAllocate(t, d, addArgs("c2", "/ns/2", testMAC, conf))
	l1, l2 := f.leases[0], f.leases[1]

	d.expireLease(l1) // stale goroutine of the replaced generation exiting late
	if d.getLease("olares-mac:"+testMAC) != l2 {
		t.Fatal("expiry of a replaced generation must not clear the current owner")
	}
	d.expireLease(l2)
	if d.getLease("olares-mac:"+testMAC) != nil || len(d.byContainer) != 0 {
		t.Fatal("expiry of the owner must clear both maps")
	}
}

func TestConcurrentAllocateSameKeyLeavesExactlyOneLease(t *testing.T) {
	d, f := newTestDaemon("192.168.128.101")
	conf := testNetconf("false")
	const n = 8
	done := make(chan error, n)
	for i := 0; i < n; i++ {
		go func(i int) {
			done <- d.Allocate(addArgs(fmt.Sprintf("c%d", i), "/ns", testMAC, conf), &current.Result{})
		}(i)
	}
	for i := 0; i < n; i++ {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if len(d.leases) != 1 || len(d.byContainer) != 1 {
		t.Fatalf("leases=%d byContainer=%d, want 1/1", len(d.leases), len(d.byContainer))
	}
	live := 0
	for _, l := range f.leases {
		if !stopped(l) {
			live++
		}
	}
	if live != 1 {
		t.Fatalf("%d leases still running, want exactly 1 (no leaked generations)", live)
	}
	if len(d.inflight) != 0 {
		t.Fatalf("in-flight lock table must be empty after all calls returned, got %d", len(d.inflight))
	}
}
