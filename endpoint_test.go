//go:build !tpsim

// SPDX-License-Identifier: GPL-3.0-only
package main

import "testing"

func TestProductionEndpointIsolation(t *testing.T) {
	cfg := testConfig()
	cfg["sim_endpoint"] = "http://sim-mijia-camera-cloud:8080"
	if _, err := parseConfig(cfg); err == nil {
		t.Fatal("production endpoint override accepted")
	}
	hosts, err := eventHosts(testConfig())
	if err != nil || len(hosts) != 2 || hosts[0] != "https://business.smartcamera.api.io.mi.com" || hosts[1] != "https://app.business.smartcamera.api.mijia.tech" {
		t.Fatal("production hosts changed")
	}
}
