// Copyright (C) 2026 Feiyu
// Copyright (C) 2026 ThingsPanel contributors
// SPDX-License-Identifier: GPL-3.0-only
// Modified: Go event-metadata-only adapter of CameraCloudClient.cs; strict validation,
// bounded complete pagination and ThingsPanel telemetry. See NOTICE.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const eventPath = "/common/app/get/eventlist"
const maxResponse = 2 << 20
const maxPages = 20

func Schema() map[string]any {
	p := map[string]any{}
	for k, title := range map[string]string{"source_id": "接入点唯一编号（绑定后固定）", "did": "摄像头 DID", "model": "摄像头型号（含 .camera.）", "name": "设备名称（可选）", "user_id": "已授权会话 userId", "c_user_id": "已授权会话 cUserId", "device_id": "已授权会话 deviceId", "user_agent": "已授权会话 UA", "service_token": "已授权会话 serviceToken", "ssecurity": "与 serviceToken 配对的 ssecurity（Base64）"} {
		p[k] = map[string]any{"type": "string", "title": title}
	}
	for _, k := range []string{"user_id", "c_user_id", "device_id", "service_token", "ssecurity"} {
		p[k].(map[string]any)["format"] = "password"
		p[k].(map[string]any)["writeOnly"] = true
	}
	p["lookback_seconds"] = map[string]any{"type": "integer", "title": "采集窗口秒数", "default": 300, "minimum": 30, "maximum": 86400}
	p["timeout_ms"] = map[string]any{"type": "integer", "title": "整次读取超时毫秒", "default": 10000, "minimum": 100, "maximum": 12000}
	simulationProperties(p)
	return map[string]any{"type": "object", "title": "米家摄像头云事件只读接入（中国区）", "properties": p, "required": []string{"source_id", "did", "model", "user_id", "c_user_id", "device_id", "user_agent", "service_token", "ssecurity"}}
}

type cameraConfig struct {
	did, model, name, cookie, ua, security string
	lookback                               int64
	timeout                                time.Duration
	hosts                                  []string
}

var identityPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

func configNumber(cfg map[string]any, k string, def, min, max int64) (int64, error) {
	v, ok := cfg[k]
	if !ok {
		return def, nil
	}
	f, err := strconv.ParseFloat(fmt.Sprint(v), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f != math.Trunc(f) || f < float64(min) || f > float64(max) {
		return 0, fmt.Errorf("invalid %s", k)
	}
	return int64(f), nil
}

func parseConfig(cfg map[string]any) (cameraConfig, error) {
	c := cameraConfig{}
	for _, k := range []string{"source_id", "did", "model", "user_id", "c_user_id", "device_id", "service_token", "ssecurity", "user_agent"} {
		if raw, ok := cfg[k].(string); ok {
			for _, b := range []byte(raw) {
				if b < 0x20 || b == 0x7f {
					return c, fmt.Errorf("invalid %s", k)
				}
			}
		}
	}
	for _, k := range []string{"source_id", "did", "model"} {
		if !identityPattern.MatchString(value(cfg, k)) {
			return c, fmt.Errorf("invalid or missing %s", k)
		}
	}
	c.did, c.model, c.name = value(cfg, "did"), value(cfg, "model"), value(cfg, "name")
	if !strings.Contains(strings.ToLower(c.model), ".camera.") {
		return c, fmt.Errorf("only ordinary .camera. models are supported")
	}
	if len(c.name) > 256 {
		return c, fmt.Errorf("name too long")
	}
	if c.name == "" {
		c.name = c.model
	}
	for _, k := range []string{"user_id", "c_user_id", "device_id", "service_token"} {
		s := value(cfg, k)
		if len(s) == 0 || len(s) > 4096 {
			return c, fmt.Errorf("invalid or missing %s", k)
		}
		for _, b := range []byte(s) {
			if b < 0x21 || b > 0x7e || strings.ContainsRune(`";,\`, rune(b)) {
				return c, fmt.Errorf("invalid %s", k)
			}
		}
	}
	c.ua = value(cfg, "user_agent")
	if c.ua == "" || len(c.ua) > 1024 {
		return c, fmt.Errorf("invalid or missing user_agent")
	}
	for _, b := range []byte(c.ua) {
		if b < 0x20 || b > 0x7e {
			return c, fmt.Errorf("invalid user_agent")
		}
	}
	c.security = value(cfg, "ssecurity")
	sec, err := base64.StdEncoding.DecodeString(c.security)
	if err != nil || len(sec) < 16 || len(sec) > 64 || base64.StdEncoding.EncodeToString(sec) != c.security {
		return c, fmt.Errorf("invalid ssecurity")
	}
	c.cookie = fmt.Sprintf("userId=%s; cUserId=%s; yetAnotherServiceToken=%s; serviceToken=%s; channel=MI_APP_STORE; countryCode=CN; PassportDeviceId=%s; locale=zh_CN", value(cfg, "user_id"), value(cfg, "c_user_id"), value(cfg, "service_token"), value(cfg, "service_token"), value(cfg, "device_id"))
	c.lookback, err = configNumber(cfg, "lookback_seconds", 300, 30, 86400)
	if err != nil {
		return c, err
	}
	timeout, err := configNumber(cfg, "timeout_ms", 10000, 100, 12000)
	if err != nil {
		return c, err
	}
	c.timeout = time.Duration(timeout) * time.Millisecond
	c.hosts, err = eventHosts(cfg)
	return c, err
}

func Discover(ctx context.Context, cfg map[string]any) ([]Device, error) {
	c, err := parseConfig(cfg)
	if err != nil {
		return nil, err
	}
	if _, err = readEvents(ctx, c); err != nil {
		return nil, err
	}
	return []Device{{ID: c.did, Name: c.name, Description: "中国区米家摄像头云看家事件元数据（只读）"}}, nil
}

func Collect(ctx context.Context, cfg map[string]any) (map[string]map[string]any, error) {
	c, err := parseConfig(cfg)
	if err != nil {
		return nil, err
	}
	if remote := value(cfg, "remote_id"); remote != "" && remote != c.did {
		return nil, fmt.Errorf("remote_id does not match configured did")
	}
	events, err := readEvents(ctx, c)
	if err != nil {
		return nil, err
	}
	data := map[string]any{"event_count": len(events), "alarm_count": 0, "total_duration_seconds": float64(0), "window_seconds": c.lookback}
	var latest event
	for _, e := range events {
		if e.alarm {
			data["alarm_count"] = data["alarm_count"].(int) + 1
		}
		data["total_duration_seconds"] = data["total_duration_seconds"].(float64) + e.duration
		if e.time > latest.time {
			latest = e
		}
	}
	if len(events) > 0 {
		data["latest_event_time_ms"] = latest.time
		data["latest_duration_seconds"] = latest.duration
	}
	return map[string]map[string]any{c.did: data}, nil
}

type event struct {
	time     int64
	duration float64
	alarm    bool
}

func readEvents(ctx context.Context, c cameraConfig) (map[string]event, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // Credentials must not be routed through ambient proxy settings.
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: c.timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	end := time.Now().UnixMilli()
	begin := end - c.lookback*1000
	cursor := end
	events := map[string]event{}
	host := ""
	for page := 0; page < maxPages; page++ {
		params := map[string]string{"did": c.did, "model": c.model, "doorBell": "false", "eventType": "Default", "needMerge": "true", "sortType": "DESC", "region": "CN", "language": "zh_CN", "beginTime": strconv.FormatInt(begin, 10), "endTime": strconv.FormatInt(cursor, 10), "limit": "50"}
		payload, _ := json.Marshal(params)
		var body map[string]json.RawMessage
		var err error
		hosts := c.hosts
		if host != "" {
			hosts = []string{host}
		}
		for _, h := range hosts {
			body, err = requestEvents(ctx, client, c, h, string(payload))
			if err == nil {
				host = h
				break
			}
			if ctx.Err() != nil {
				return nil, fmt.Errorf("cloud event read timed out or cancelled")
			}
		}
		if err != nil {
			return nil, err
		}
		units, more, next, err := eventPage(body)
		if err != nil {
			return nil, err
		}
		for _, raw := range units {
			id, e, err := parseEvent(raw)
			if err != nil {
				return nil, err
			}
			if e.time < begin || e.time > end {
				return nil, fmt.Errorf("event timestamp outside requested window")
			}
			if previous, ok := events[id]; ok && previous != e {
				return nil, fmt.Errorf("conflicting duplicate event")
			}
			events[id] = e
		}
		if !more {
			return events, nil
		}
		if len(units) == 0 || next < begin || next >= cursor {
			return nil, fmt.Errorf("invalid or non-progressing pagination")
		}
		cursor = next
	}
	return nil, fmt.Errorf("event pagination exceeds %d pages; narrow lookback_seconds", maxPages)
}

func boundedRead(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxResponse+1))
	if err != nil || len(b) > maxResponse {
		return nil, fmt.Errorf("invalid or oversized cloud response")
	}
	return b, nil
}

func requestEvents(ctx context.Context, client *http.Client, c cameraConfig, host, data string) (map[string]json.RawMessage, error) {
	nonce, err := nonceAt(time.Now())
	if err != nil {
		return nil, fmt.Errorf("nonce generation failed")
	}
	q, key := encryptedQuery(eventPath, data, c.security, nonce)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, host+eventPath+"?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("invalid cloud request")
	}
	req.Header.Set("Cookie", c.cookie)
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("miot-encrypt-algorithm", "ENCRYPT-RC4")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cloud transport failed (credentials and URL redacted)")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cloud HTTP %d", resp.StatusCode)
	}
	b, err := boundedRead(resp.Body)
	if err != nil {
		return nil, err
	}
	b = bytes.TrimSpace(b)
	if !bytes.HasPrefix(b, []byte("{")) {
		cipher, err := base64.StdEncoding.DecodeString(string(b))
		if err != nil {
			return nil, fmt.Errorf("invalid encrypted cloud response")
		}
		b = rc4Transform(key, cipher)
	}
	if len(b) > 1 && b[0] == 0x1f && b[1] == 0x8b {
		gz, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, fmt.Errorf("invalid compressed cloud response")
		}
		defer gz.Close()
		b, err = boundedRead(gz)
		if err != nil {
			return nil, err
		}
	}
	var root map[string]json.RawMessage
	if json.Unmarshal(b, &root) != nil || root == nil {
		return nil, fmt.Errorf("invalid cloud JSON")
	}
	if raw, ok := root["code"]; ok {
		code, err := integer(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid cloud result code")
		}
		if code != 0 {
			return nil, fmt.Errorf("cloud rejected authorized session or request (code %d)", code)
		}
	}
	if data, ok := root["data"]; ok {
		var body map[string]json.RawMessage
		if json.Unmarshal(data, &body) != nil || body == nil {
			return nil, fmt.Errorf("invalid cloud data envelope")
		}
		root = body
	}
	return root, nil
}

func numeric(raw json.RawMessage) (float64, error) {
	s := strings.TrimSpace(string(raw))
	if len(s) > 0 && s[0] == '"' {
		if json.Unmarshal(raw, &s) != nil {
			return 0, fmt.Errorf("invalid number")
		}
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("invalid number")
	}
	return f, nil
}
func integer(raw json.RawMessage) (int64, error) {
	f, err := numeric(raw)
	if err != nil || math.Trunc(f) != f || f > 9007199254740991 || f < -9007199254740991 {
		return 0, fmt.Errorf("invalid integer")
	}
	return int64(f), nil
}
func boolean(raw json.RawMessage) (bool, error) {
	s := strings.TrimSpace(string(raw))
	if len(s) > 0 && s[0] == '"' {
		if json.Unmarshal(raw, &s) != nil {
			return false, fmt.Errorf("invalid bool")
		}
	}
	switch s {
	case "true", "1":
		return true, nil
	case "false", "0":
		return false, nil
	}
	return false, fmt.Errorf("invalid bool")
}
func eventPage(body map[string]json.RawMessage) ([]map[string]json.RawMessage, bool, int64, error) {
	var units []map[string]json.RawMessage
	found := false
	for _, k := range []string{"thirdPartPlayUnits", "playUnits", "events", "eventList"} {
		if raw, ok := body[k]; ok {
			if json.Unmarshal(raw, &units) != nil || units == nil {
				return nil, false, 0, fmt.Errorf("invalid event list")
			}
			found = true
			break
		}
	}
	if !found {
		return nil, false, 0, fmt.Errorf("missing event list")
	}
	if len(units) > 50 {
		return nil, false, 0, fmt.Errorf("event page exceeds requested limit")
	}
	// The server must explicitly confirm completion; absence must not mean zero or complete.
	more, err := boolean(body["isContinue"])
	if err != nil {
		return nil, false, 0, fmt.Errorf("missing or invalid pagination flag")
	}
	var next int64
	if more {
		next, err = integer(body["nextTime"])
		if err != nil {
			return nil, false, 0, fmt.Errorf("invalid pagination cursor")
		}
	}
	return units, more, next, nil
}
func parseEvent(raw map[string]json.RawMessage) (string, event, error) {
	var e event
	if raw == nil {
		return "", e, fmt.Errorf("invalid event")
	}
	ts := raw["createTime"]
	if len(ts) == 0 {
		ts = raw["time"]
	}
	if len(ts) == 0 {
		ts = raw["timestamp"]
	}
	t, err := integer(ts)
	if err != nil || t <= 0 {
		return "", e, fmt.Errorf("invalid event time")
	}
	if t < 10000000000 {
		t *= 1000
	}
	e.time = t
	e.duration, err = numeric(raw["duration"])
	if err != nil || e.duration < 0 || e.duration > 86400 {
		return "", e, fmt.Errorf("invalid or missing event duration")
	}
	e.alarm, err = boolean(raw["isAlarm"])
	if err != nil {
		return "", e, fmt.Errorf("invalid or missing event alarm flag")
	}
	var id, kind string
	if v, ok := raw["fileId"]; ok && json.Unmarshal(v, &id) != nil {
		return "", e, fmt.Errorf("invalid event file id")
	}
	if v, ok := raw["eventType"]; ok && json.Unmarshal(v, &kind) != nil {
		return "", e, fmt.Errorf("invalid event type")
	}
	if id == "" {
		id = fmt.Sprintf("time:%d:%s", e.time, kind)
	} else {
		id = "file:" + id
	}
	return id, e, nil
}
