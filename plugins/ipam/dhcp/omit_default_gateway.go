// Copyright 2015 CNI authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// omit_default_gateway.go supports the optional ipam field "omitDefaultGateway".
// When enabled, DHCP may still return a default gateway in the ACK, but the plugin
// does not publish it in the CNI result (no IPConfig.Gateway and no 0.0.0.0/0 or ::/0 routes).
// See README-omitDefaultGateway.md in this directory for NAD examples.

package main

import "github.com/containernetworking/cni/pkg/types"

// stripDefaultRoutes returns a copy of in without IPv4 or IPv6 default routes.
func stripDefaultRoutes(in []*types.Route) []*types.Route {
	if len(in) == 0 {
		return in
	}
	out := make([]*types.Route, 0, len(in))
	for _, r := range in {
		if r == nil {
			continue
		}
		s := r.Dst.String()
		if s == "0.0.0.0/0" || s == "::/0" {
			continue
		}
		out = append(out, r)
	}
	return out
}
