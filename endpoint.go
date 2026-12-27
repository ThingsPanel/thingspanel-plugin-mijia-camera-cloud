//go:build !tpsim

// SPDX-License-Identifier: GPL-3.0-only
package main

import "fmt"

func eventHosts(cfg map[string]any) ([]string, error) {
	if _, ok := cfg["sim_endpoint"]; ok {
		return nil, fmt.Errorf("sim_endpoint requires an explicit tpsim build")
	}
	return []string{"https://business.smartcamera.api.io.mi.com", "https://app.business.smartcamera.api.mijia.tech"}, nil
}

func simulationProperties(map[string]any) {}
