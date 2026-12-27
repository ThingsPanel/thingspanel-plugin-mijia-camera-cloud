// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testConfig() map[string]any {
	return map[string]any{"source_id": "lab-camera", "did": "123456789", "model": "chuangmi.camera.ipc019", "user_id": "demo-user", "c_user_id": "demo-cuser", "device_id": "demo-device", "user_agent": "authorized-session-test", "service_token": "demo-token", "ssecurity": "MDEyMzQ1Njc4OWFiY2RlZg=="}
}

func serveConfig(t *testing.T, fn http.HandlerFunc) (cameraConfig, *httptest.Server) {
	t.Helper()
	c, err := parseConfig(testConfig())
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(fn)
	t.Cleanup(s.Close)
	c.hosts = []string{s.URL}
	return c, s
}

func TestConfigRejections(t *testing.T) {
	for _, tc := range []struct {
		k string
		v any
	}{{"source_id", ""}, {"did", "x\n"}, {"model", "a.doorbell.b"}, {"service_token", "secret;other=evil"}, {"ssecurity", "not-base64"}, {"user_agent", "injected\r\n"}, {"lookback_seconds", 0}, {"lookback_seconds", 300.1}, {"timeout_ms", 13000}, {"c_user_id", ""}} {
		t.Run(tc.k+fmt.Sprint(tc.v), func(t *testing.T) {
			cfg := testConfig()
			cfg[tc.k] = tc.v
			if _, err := parseConfig(cfg); err == nil {
				t.Fatal("accepted invalid config")
			}
		})
	}
	cfg := testConfig()
	cfg["lookback_seconds"] = "300"
	cfg["timeout_ms"] = "1000"
	out, err := driverConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = parseConfig(out); err != nil {
		t.Fatal(err)
	}
	if _, err = Collect(context.Background(), map[string]any{}); err == nil {
		t.Fatal("missing credentials accepted")
	}
	cfg = testConfig()
	cfg["remote_id"] = "wrong"
	if _, err = Collect(context.Background(), cfg); err == nil {
		t.Fatal("wrong remote accepted")
	}
	props := Schema()["properties"].(map[string]any)
	for _, k := range []string{"service_token", "ssecurity", "user_id", "c_user_id", "device_id"} {
		if props[k].(map[string]any)["format"] != "password" {
			t.Fatal("credential not masked", k)
		}
	}
}

func TestCompletePaginationAndEncryption(t *testing.T) {
	calls := 0
	c, _ := serveConfig(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || r.URL.Path != eventPath || r.Header.Get("miot-encrypt-algorithm") != "ENCRYPT-RC4" || !strings.Contains(r.Header.Get("Cookie"), "serviceToken=demo-token;") {
			t.Error("incorrect authorized request")
		}
		q := r.URL.Query()
		n := q.Get("_nonce")
		nb, err := base64.StdEncoding.DecodeString(n)
		if err != nil || len(nb) != 12 {
			t.Error("bad nonce")
		}
		_, key := encryptedQuery(eventPath, "", testConfig()["ssecurity"].(string), n)
		cipher, err := base64.StdEncoding.DecodeString(q.Get("data"))
		if err != nil {
			t.Fatal(err)
		}
		plain := string(rc4Transform(key, cipher))
		expected, _ := encryptedQuery(eventPath, plain, testConfig()["ssecurity"].(string), n)
		if expected.Encode() != q.Encode() {
			t.Error("bad signature")
		}
		var p map[string]string
		if json.Unmarshal([]byte(plain), &p) != nil {
			t.Fatal("bad data")
		}
		if p["limit"] != "50" || p["doorBell"] != "false" || p["did"] != "123456789" {
			t.Error("bad event query")
		}
		begin, _ := integer(json.RawMessage(p["beginTime"]))
		end := begin + 300000
		e1 := map[string]any{"fileId": "one", "createTime": end - 5000, "duration": 6.5, "isAlarm": true}
		e2 := map[string]any{"fileId": "two", "createTime": end - 10000, "duration": "12", "isAlarm": "false"}
		var body any
		if calls == 1 {
			body = map[string]any{"code": 0, "data": map[string]any{"thirdPartPlayUnits": []any{e1}, "isContinue": true, "nextTime": end - 5000}}
		} else {
			if p["endTime"] != fmt.Sprint(end-5000) {
				t.Error("cursor did not advance")
			}
			body = map[string]any{"code": "0", "data": map[string]any{"thirdPartPlayUnits": []any{e1, e2}, "isContinue": false}}
		}
		b, _ := json.Marshal(body)
		var zipped bytes.Buffer
		gz := gzip.NewWriter(&zipped)
		_, _ = gz.Write(b)
		_ = gz.Close()
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(rc4Transform(key, zipped.Bytes()))))
	})
	events, err := readEvents(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(events) != 2 {
		t.Fatalf("calls=%d events=%d", calls, len(events))
	}
	if events["file:one"].duration != 6.5 || events["file:two"].alarm {
		t.Fatal("bad parsed metadata")
	}
}

func TestCloudFailuresAreNotZeroReadings(t *testing.T) {
	for _, body := range []string{`{"code":4,"message":"demo-token"}`, `{"code":"bad"}`, `{"code":0,"data":{}}`, `{"events":null,"isContinue":false}`, `{"events":[],"isContinue":true,"nextTime":1}`, `{"events":[]}`, `{"events":[null],"isContinue":false}`, `{"events":[{"createTime":1,"duration":2,"isAlarm":true}],"isContinue":false}`, `{"events":[],"isContinue":"broken"}`, `{"data":null}`, `not base64`, strings.Repeat("x", maxResponse+1)} {
		t.Run(fmt.Sprint(len(body))+body[:min(20, len(body))], func(t *testing.T) {
			c, _ := serveConfig(t, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
			events, err := readEvents(context.Background(), c)
			if err == nil || events != nil {
				t.Fatal("failure became telemetry")
			}
			if strings.Contains(err.Error(), "demo-token") {
				t.Fatal("credential leak")
			}
		})
	}
	for _, status := range []int{302, 401, 403, 429, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			c, _ := serveConfig(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "http://127.0.0.1:1/stolen")
				w.WriteHeader(status)
			})
			if _, err := readEvents(context.Background(), c); err == nil {
				t.Fatal("HTTP failure accepted")
			}
		})
	}
}

func TestEmptyWindowAndCancellation(t *testing.T) {
	c, _ := serveConfig(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"code":0,"data":{"events":[],"isContinue":false}}`)
	})
	events, err := readEvents(context.Background(), c)
	if err != nil || len(events) != 0 {
		t.Fatalf("valid empty failed: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = readEvents(ctx, c); err == nil {
		t.Fatal("cancel ignored")
	}
	c, _ = serveConfig(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	c.timeout = 100 * time.Millisecond
	start := time.Now()
	if _, err = readEvents(context.Background(), c); err == nil || time.Since(start) > time.Second {
		t.Fatal("timeout not bounded")
	}
}

func TestEventValidation(t *testing.T) {
	for _, raw := range []string{`{}`, `{"createTime":1700000000000,"duration":-1,"isAlarm":true}`, `{"createTime":1700000000000,"duration":"NaN","isAlarm":true}`, `{"createTime":1700000000000,"duration":2}`, `{"createTime":1700000000000,"duration":2,"isAlarm":true,"fileId":4}`} {
		var item map[string]json.RawMessage
		_ = json.Unmarshal([]byte(raw), &item)
		if _, _, err := parseEvent(item); err == nil {
			t.Fatal("invalid event accepted", raw)
		}
	}
	var item map[string]json.RawMessage
	_ = json.Unmarshal([]byte(`{"time":"1700000000","duration":1,"isAlarm":0,"eventType":"Motion"}`), &item)
	id, e, err := parseEvent(item)
	if err != nil || e.time != 1700000000000 || id != "time:1700000000000:Motion" {
		t.Fatal("seconds/fallback failed", err)
	}
}

func TestPaginationStopsWithError(t *testing.T) {
	for _, mode := range []string{"stalled", "overflow", "conflict"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			c, _ := serveConfig(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				q := r.URL.Query()
				_, key := encryptedQuery(eventPath, "", testConfig()["ssecurity"].(string), q.Get("_nonce"))
				cipher, _ := base64.StdEncoding.DecodeString(q.Get("data"))
				var p map[string]string
				_ = json.Unmarshal(rc4Transform(key, cipher), &p)
				cursor, _ := integer(json.RawMessage(p["endTime"]))
				begin, _ := integer(json.RawMessage(p["beginTime"]))
				next := cursor - 1
				if mode == "stalled" {
					next = cursor
				}
				duration := 1
				if mode == "conflict" {
					duration = calls
				}
				fmt.Fprintf(w, `{"events":[{"fileId":"same","createTime":%d,"duration":%d,"isAlarm":true}],"isContinue":true,"nextTime":%d}`, begin+1000, duration, next)
			})
			if _, err := readEvents(context.Background(), c); err == nil {
				t.Fatal("incomplete collection accepted")
			}
			if calls > maxPages {
				t.Fatal("unbounded pagination")
			}
		})
	}
}
