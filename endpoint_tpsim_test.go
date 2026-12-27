//go:build tpsim

// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestSimulationEndpointIsolation(t *testing.T) {
	for _, raw := range []string{"http://evil:8080", "https://sim-mijia-camera-cloud:8080", "http://127.0.0.1:80/?token=x", "http://u:p@127.0.0.1:80", "http://127.0.0.1:80/a"} {
		cfg := testConfig()
		cfg["sim_endpoint"] = raw
		if _, err := parseConfig(cfg); err == nil {
			t.Fatal("invalid simulator accepted", raw)
		}
	}
}

func TestDiscoverCollectPublicInterface(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"code":0,"data":{"events":[{"fileId":"f","createTime":%d,"duration":3,"isAlarm":true}],"isContinue":false}}`, time.Now().UnixMilli()-1000)
	}))
	defer s.Close()
	cfg := testConfig()
	cfg["sim_endpoint"] = s.URL
	d, err := Discover(context.Background(), cfg)
	if err != nil || len(d) != 1 || d[0].ID != "123456789" {
		t.Fatal("discovery failed", err)
	}
	cfg["remote_id"] = d[0].ID
	values, err := Collect(context.Background(), cfg)
	if err != nil || values[d[0].ID]["event_count"] != 1 || values[d[0].ID]["total_duration_seconds"] != float64(3) {
		t.Fatal("telemetry failed", err, values)
	}
}

// Explicit opt-in only; never contacts production or requires a running simulator for go test.
func TestLiveCase(t *testing.T) {
	endpoint := os.Getenv("TP_SIM_CASE_ENDPOINT")
	if endpoint == "" {
		t.Skip("set TP_SIM_CASE_ENDPOINT for standalone simulator acceptance")
	}
	b, err := os.ReadFile("live/case.json")
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Config   map[string]any     `json:"config"`
		Remote   string             `json:"remote_id"`
		Expected map[string]float64 `json:"expected"`
	}
	if json.Unmarshal(b, &c) != nil {
		t.Fatal("invalid case")
	}
	c.Config["sim_endpoint"] = endpoint
	d, err := Discover(context.Background(), c.Config)
	if err != nil || len(d) != 1 || d[0].ID != c.Remote {
		t.Fatal("live discover", err)
	}
	c.Config["remote_id"] = c.Remote
	values, err := Collect(context.Background(), c.Config)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range c.Expected {
		raw, _ := json.Marshal(values[c.Remote][k])
		got, err := numeric(raw)
		if err != nil || got != v {
			t.Fatalf("%s got %s want %v", k, raw, v)
		}
	}
}
