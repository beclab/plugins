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
	"encoding/hex"
	"errors"
	"net"
	"strings"
)

const (
	// cniArgOlaresMAC is the netconf args.cni key the Olares webhook injects
	// through the Multus selection "cni-args" field.
	cniArgOlaresMAC = "OLARES_MAC"
	// cniArgMultusMAC is the CNI_ARGS key Multus sets on ADD when the network
	// selection carries an explicit "mac" (multus DelegateAdd).
	cniArgMultusMAC = "MAC"
	// stableMACKeyPrefix namespaces d.leases keys derived from the MAC the
	// network selection names, so they can never collide with legacy
	// containerID/netName/ifName keys.
	stableMACKeyPrefix = "olares-mac:"
)

// leaseIdentity is the DHCP client identity resolved for one CNI ADD.
type leaseIdentity struct {
	// key indexes d.leases. Derived from the selection's MAC it is stable across
	// Pod generations of the same instance; the legacy fallback is unique per
	// container generation.
	key string
	// option is the wire value of DHCP option 61 including the type byte
	// (RFC 2132 section 9.14): 0x01 followed by the 6-byte MAC for stable-MAC
	// identities, 0x00 followed by the opaque legacy string otherwise.
	option []byte
	// stableMAC is true when the identity was derived from a MAC the network
	// selection names (via args.cni or CNI_ARGS) rather than from the container
	// id. It selects the modifier order that lets this identity override any
	// NAD "provide" client identifier. Whether such a MAC is in fact stable
	// across Pod generations is up to whoever sets it: the Olares webhook keeps
	// it per app instance, a selection carrying a random MAC would get a new
	// key per generation, which is the legacy behaviour and not an error.
	stableMAC bool
}

// label returns a printable form for logs: lowercase hex of the option value
// for stable-MAC identities (the bytes are not UTF-8), the string otherwise.
func (id leaseIdentity) label() string {
	if id.stableMAC {
		return hex.EncodeToString(id.option)
	}
	return id.key
}

func parseCNIArgs(cniArgs string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(cniArgs, ";") {
		kv := strings.SplitN(pair, "=", 2)
		if len(kv) == 2 && kv[0] != "" {
			out[kv[0]] = kv[1]
		}
	}
	return out
}

func parseEUI48(s string) (net.HardwareAddr, error) {
	if s == "" {
		return nil, errors.New("empty MAC")
	}
	mac, err := net.ParseMAC(s)
	if err != nil {
		return nil, err
	}
	if len(mac) != 6 {
		return nil, errors.New("MAC is not EUI-48")
	}
	return mac, nil
}

// resolveIdentity derives the client identity in this order:
//  1. netconf args.cni.OLARES_MAC (injected by the platform webhook),
//  2. CNI_ARGS MAC= (set by Multus when the selection carries "mac"),
//  3. the legacy containerID/netName/ifName string (type 0x00).
//
// A candidate MAC that is not a valid EUI-48 falls through to the legacy form.
func resolveIdentity(conf *NetConf, cniArgs, containerID, netName, ifName string) leaseIdentity {
	var candidate string
	if conf != nil && conf.Args != nil {
		candidate = conf.Args.CNI[cniArgOlaresMAC]
	}
	if candidate == "" {
		candidate = parseCNIArgs(cniArgs)[cniArgMultusMAC]
	}
	if mac, err := parseEUI48(candidate); err == nil {
		opt := make([]byte, 0, 1+len(mac))
		opt = append(opt, 0x01)
		opt = append(opt, mac...)
		return leaseIdentity{key: stableMACKeyPrefix + mac.String(), option: opt, stableMAC: true}
	}
	legacy := generateClientID(containerID, netName, ifName)
	opt := make([]byte, 0, 1+len(legacy))
	opt = append(opt, 0x00)
	opt = append(opt, []byte(legacy)...)
	return leaseIdentity{key: legacy, option: opt}
}
