// Copyright 2015 CNI authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/rpc"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/coreos/go-systemd/v22/activation"

	"github.com/containernetworking/cni/pkg/skel"
	current "github.com/containernetworking/cni/pkg/types/100"
	bv "github.com/containernetworking/plugins/pkg/utils/buildversion"
	"github.com/vishvananda/netlink"
)

var errNoMoreTries = errors.New("no more tries")

type DHCP struct {
	mux    sync.Mutex
	leases map[string]*DHCPLease
	// byContainer maps a container ID to its d.leases key so CNI DEL can find
	// the lease without re-deriving the identity (DEL may carry neither the
	// netns nor the MAC).
	byContainer map[string]string
	// inflight serialises ADD/DEL per lease key so a replacement is
	// acquire -> register -> stop-old with no interleaving.
	inflightMu sync.Mutex
	inflight   map[string]*keyedLock
	// acquire is the lease factory; tests inject a fake.
	acquire func(spec leaseSpec) (*DHCPLease, error)

	observedIPs         map[string]net.IP
	hostNetnsPrefix     string
	clientTimeout       time.Duration
	clientResendMax     time.Duration
	clientResendTimeout time.Duration
	broadcast           bool
}

func newDHCP(clientTimeout, clientResendMax time.Duration, resendTimeout time.Duration) *DHCP {
	d := &DHCP{
		leases:              make(map[string]*DHCPLease),
		byContainer:         make(map[string]string),
		inflight:            make(map[string]*keyedLock),
		observedIPs:         make(map[string]net.IP),
		clientTimeout:       clientTimeout,
		clientResendMax:     clientResendMax,
		clientResendTimeout: resendTimeout,
	}
	d.acquire = func(spec leaseSpec) (*DHCPLease, error) {
		return acquireLeaseSpec(spec, d.clientTimeout, d.clientResendMax, d.clientResendTimeout, d.broadcast)
	}
	return d
}

type keyedLock struct {
	mu   sync.Mutex
	refs int
}

// lockKey takes the per-key in-flight lock and returns its release func.
// Entries are reference counted so legacy per-generation keys do not accumulate.
func (d *DHCP) lockKey(key string) func() {
	d.inflightMu.Lock()
	e := d.inflight[key]
	if e == nil {
		e = &keyedLock{}
		d.inflight[key] = e
	}
	e.refs++
	d.inflightMu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		d.inflightMu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(d.inflight, key)
		}
		d.inflightMu.Unlock()
	}
}

// TODO: current client ID is too long. At least the container ID should not be used directly.
// A separate issue is necessary to ensure no breaking change is affecting other users.
func generateClientID(containerID string, netName string, ifName string) string {
	clientID := containerID + "/" + netName + "/" + ifName
	// defined in RFC 2132, length size can not be larger than 1 octet. So we truncate 254 to make everyone happy.
	if len(clientID) > 254 {
		clientID = clientID[0:254]
	}
	return clientID
}

// Allocate acquires an IP from a DHCP server for a specified container.
// The acquired lease will be maintained until Release() is called.
//
// Ownership rules: with a stable-MAC identity the lease
// key is shared across Pod generations of one instance, so
//   - the same container re-entering reuses its lease;
//   - a new generation first acquires its own lease, then replaces the map
//     entry, then stops the previous generation (never stop-then-acquire);
//   - a failed acquisition leaves the previous generation untouched.
func (d *DHCP) Allocate(args *skel.CmdArgs, result *current.Result) error {
	conf := NetConf{}
	if err := json.Unmarshal(args.StdinData, &conf); err != nil {
		return fmt.Errorf("error parsing netconf: %v", err)
	}
	if conf.IPAM == nil {
		return fmt.Errorf("netconf has no ipam section")
	}

	opts, err := prepareOptions(args.Args, conf.IPAM.ProvideOptions, conf.IPAM.RequestOptions)
	if err != nil {
		return err
	}

	id := resolveIdentity(&conf, args.Args, args.ContainerID, conf.Name, args.IfName)
	unlock := d.lockKey(id.key)
	defer unlock()

	if existing := d.getLease(id.key); existing != nil && existing.containerID == args.ContainerID {
		existing.Check()
		return d.fillResult(existing, &conf, result)
	}

	hostNetns := d.hostNetnsPrefix + args.Netns
	instanceKey := stableInstanceKey(args.Args, "")
	key := id.key
	spec := leaseSpec{
		identity:    id,
		containerID: args.ContainerID,
		netns:       hostNetns,
		ifName:      args.IfName,
		opts:        opts,
		sendRelease: conf.IPAM.sendRelease(),
		onExpire:    d.expireLease,
		onACK: func(ackIP, serverIP net.IP, link netlink.Link) {
			mac := ""
			if link != nil && link.Attrs() != nil {
				mac = link.Attrs().HardwareAddr.String()
			}
			if instanceKey == "unknown" {
				instanceKey = stableInstanceKey(args.Args, mac)
			}
			d.recordDHCPACK(mac, instanceKey, key, ackIP, serverIP)
		},
	}

	l, err := d.acquire(spec)
	if err != nil {
		// The previous generation, if any, keeps its lease.
		return err
	}
	if err := d.fillResult(l, &conf, result); err != nil {
		l.Stop()
		return err
	}

	// Register first, stop the old generation second.
	if old := d.replaceLease(id.key, l); old != nil {
		log.Printf("%v: replacing lease of container %q with container %q", id.key, old.containerID, l.containerID)
		old.Stop()
	}
	return nil
}

func (d *DHCP) fillResult(l *DHCPLease, conf *NetConf, result *current.Result) error {
	ipn, err := l.IPNet()
	if err != nil {
		return err
	}

	gw := l.Gateway()
	routes := l.Routes()
	if conf.IPAM != nil && conf.IPAM.OmitDefaultGateway {
		gw = nil
		routes = stripDefaultRoutes(routes)
	}

	result.IPs = []*current.IPConfig{{
		Address: *ipn,
		Gateway: gw,
	}}
	result.Routes = routes
	if conf.IPAM != nil && conf.IPAM.Priority != 0 {
		for _, r := range result.Routes {
			r.Priority = conf.IPAM.Priority
		}
	}
	return nil
}

func stableInstanceKey(cniArgs, mac string) string {
	if key := parseCNIArgs(cniArgs)["OLARES_INSTANCE_KEY"]; key != "" {
		return key
	}
	if mac != "" {
		return "mac/" + mac
	}
	return "unknown"
}

func (d *DHCP) recordDHCPACK(mac, instanceKey, clientID string, ip, serverIP net.IP) {
	d.mux.Lock()
	if d.observedIPs == nil {
		d.observedIPs = make(map[string]net.IP)
	}
	var previous net.IP
	if value := d.observedIPs[mac]; value != nil {
		previous = append(net.IP(nil), value...)
	}
	d.observedIPs[mac] = append(net.IP(nil), ip...)
	d.mux.Unlock()

	event := map[string]interface{}{
		"event":                "dhcp_ack",
		"mac":                  mac,
		"instance_key":         instanceKey,
		"client_id":            clientID,
		"yiaddr":               ip.String(),
		"server_identifier":    serverIP.String(),
		"ip_changed":           previous != nil && !previous.Equal(ip),
		"previous_ip_observed": previous != nil,
	}
	if previous != nil {
		event["previous_yiaddr"] = previous.String()
	}
	raw, err := json.Marshal(event)
	if err != nil {
		log.Printf("dhcp_ack_log_error mac=%s client_id=%s err=%v", mac, clientID, err)
		return
	}
	log.Printf("%s", raw)
}

// Release stops maintenance of the lease acquired in Allocate(). Whether a
// DHCPRELEASE is sent is decided by the lease's sendRelease flag captured on
// ADD. The lease is found through the container index, so DEL works without
// a netns and without the MAC being present in CNI_ARGS; a DEL for a container
// that no longer owns the key (a late DEL after the next generation took
// over) is ignored.
func (d *DHCP) Release(args *skel.CmdArgs, _ *struct{}) error {
	// The index answers without the netconf, so a lease this daemon owns is
	// released even when the netconf no longer parses. Only the fallback needs
	// it, to derive the identity of a lease that is not indexed.
	key, ok := d.keyForContainer(args.ContainerID)
	if !ok {
		conf := NetConf{}
		if err := json.Unmarshal(args.StdinData, &conf); err != nil {
			return fmt.Errorf("error parsing netconf: %v", err)
		}
		key = resolveIdentity(&conf, args.Args, args.ContainerID, conf.Name, args.IfName).key
	}
	unlock := d.lockKey(key)
	defer unlock()

	l := d.getLease(key)
	if l == nil {
		return nil
	}
	if l.containerID != args.ContainerID {
		log.Printf("%v: ignoring DEL from container %q, lease is owned by %q", key, args.ContainerID, l.containerID)
		return nil
	}
	d.clearLeaseIf(key, l)
	l.Stop()
	return nil
}

func (d *DHCP) getLease(clientID string) *DHCPLease {
	d.mux.Lock()
	defer d.mux.Unlock()

	l, ok := d.leases[clientID]
	if !ok {
		return nil
	}
	return l
}

func (d *DHCP) keyForContainer(containerID string) (string, bool) {
	d.mux.Lock()
	defer d.mux.Unlock()
	key, ok := d.byContainer[containerID]
	return key, ok
}

// replaceLease registers l under key and returns the entry it displaced, if any.
func (d *DHCP) replaceLease(key string, l *DHCPLease) *DHCPLease {
	d.mux.Lock()
	defer d.mux.Unlock()

	old := d.leases[key]
	d.leases[key] = l
	if old != nil && old.containerID != l.containerID && d.byContainer[old.containerID] == key {
		delete(d.byContainer, old.containerID)
	}
	if l.containerID != "" {
		d.byContainer[l.containerID] = key
	}
	return old
}

// clearLeaseIf removes key only if it still points at l (compare-on-owner).
func (d *DHCP) clearLeaseIf(key string, l *DHCPLease) bool {
	d.mux.Lock()
	defer d.mux.Unlock()

	cur, ok := d.leases[key]
	if !ok || cur != l {
		return false
	}
	delete(d.leases, key)
	if l.containerID != "" && d.byContainer[l.containerID] == key {
		delete(d.byContainer, l.containerID)
	}
	return true
}

// expireLease is the maintain() exit hook: an expired lease drops its own
// entry, never an entry a newer generation has since taken over.
func (d *DHCP) expireLease(l *DHCPLease) {
	if d.clearLeaseIf(l.clientID, l) {
		log.Printf("%v: expired lease of container %q removed", l.clientID, l.containerID)
	}
}

func getListener(socketPath string) (net.Listener, error) {
	l, err := activation.Listeners()
	if err != nil {
		return nil, err
	}

	switch {
	case len(l) == 0:
		if err := os.MkdirAll(filepath.Dir(socketPath), 0o700); err != nil {
			return nil, err
		}
		return net.Listen("unix", socketPath)

	case len(l) == 1:
		if l[0] == nil {
			return nil, fmt.Errorf("LISTEN_FDS=1 but no FD found")
		}
		return l[0], nil

	default:
		return nil, fmt.Errorf("Too many (%v) FDs passed through socket activation", len(l))
	}
}

func runDaemon(
	pidfilePath, hostPrefix, socketPath string,
	dhcpClientTimeout time.Duration, resendMax time.Duration, resendTimeout time.Duration,
	broadcast bool,
) error {
	log.Printf("%s", bv.BuildString("dhcp daemon"))

	// since other goroutines (on separate threads) will change namespaces,
	// ensure the RPC server does not get scheduled onto those
	runtime.LockOSThread()

	// Write the pidfile
	if pidfilePath != "" {
		if !filepath.IsAbs(pidfilePath) {
			return fmt.Errorf("Error writing pidfile %q: path not absolute", pidfilePath)
		}
		if err := os.WriteFile(pidfilePath, []byte(fmt.Sprintf("%d", os.Getpid())), 0o644); err != nil {
			return fmt.Errorf("Error writing pidfile %q: %v", pidfilePath, err)
		}
	}

	l, err := getListener(hostPrefix + socketPath)
	if err != nil {
		return fmt.Errorf("Error getting listener: %v", err)
	}

	srv := http.Server{}
	exit := make(chan os.Signal, 1)
	done := make(chan bool, 1)
	signal.Notify(exit, os.Interrupt, syscall.SIGTERM)

	go func() {
		<-exit
		srv.Shutdown(context.TODO())
		os.Remove(hostPrefix + socketPath)
		os.Remove(pidfilePath)

		done <- true
	}()

	dhcp := newDHCP(dhcpClientTimeout, resendMax, resendTimeout)
	dhcp.hostNetnsPrefix = hostPrefix
	dhcp.broadcast = broadcast
	rpc.Register(dhcp)
	rpc.HandleHTTP()
	srv.Serve(l)

	<-done
	return nil
}
