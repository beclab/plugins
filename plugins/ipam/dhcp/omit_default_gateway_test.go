// Copyright 2015 CNI authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.

package main

import (
	"net"
	"testing"

	"github.com/containernetworking/cni/pkg/types"
)

func TestStripDefaultRoutes(t *testing.T) {
	_, def4, _ := net.ParseCIDR("0.0.0.0/0")
	_, def6, _ := net.ParseCIDR("::/0")
	_, lan, _ := net.ParseCIDR("192.168.1.0/24")

	in := []*types.Route{
		{Dst: *def4, GW: net.ParseIP("192.168.1.1")},
		{Dst: *lan, GW: net.ParseIP("192.168.1.1")},
		nil,
		{Dst: *def6, GW: net.ParseIP("fe80::1")},
	}
	out := stripDefaultRoutes(in)
	if len(out) != 1 {
		t.Fatalf("len=%d want 1: %+v", len(out), out)
	}
	if out[0].Dst.String() != "192.168.1.0/24" {
		t.Fatalf("got %s", out[0].Dst.String())
	}
}

func TestStripDefaultRoutesEmpty(t *testing.T) {
	if stripDefaultRoutes(nil) != nil {
		t.Fatal("nil in nil out")
	}
	if len(stripDefaultRoutes([]*types.Route{})) != 0 {
		t.Fatal("empty")
	}
}
