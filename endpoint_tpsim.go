//go:build tpsim

// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"fmt"
	"net"
	"net/url"
)

func eventHosts(cfg map[string]any) ([]string, error) {
	raw := value(cfg, "sim_endpoint")
	if raw == "" {
		return []string{"https://business.smartcamera.api.io.mi.com", "https://app.business.smartcamera.api.mijia.tech"}, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Port() == "" {
		return nil, fmt.Errorf("invalid local simulation endpoint")
	}
	ip := net.ParseIP(u.Hostname())
	if u.Hostname() != "sim-mijia-camera-cloud" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("simulation endpoint must use sim-mijia-camera-cloud or loopback")
	}
	return []string{u.Scheme + "://" + u.Host}, nil
}

func simulationProperties(p map[string]any) {
	p["sim_endpoint"] = map[string]any{"type": "string", "title": "仅测试构建：模拟端点"}
}
