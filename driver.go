// SPDX-License-Identifier: Apache-2.0
package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	eventPath = "/common/app/get/eventlist"
	maxPages  = 20
)

type cameraConfig struct {
	hosts                             []string
	timeout                           time.Duration
	seconds                           int
	did, model, name, agent, security string
	cookies                           []http.Cookie
}

var cameraFields = []string{"source_id", "did", "model", "user_agent", "user_id", "c_user_id", "device_id", "service_token", "ssecurity"}

func Schema() map[string]any {
	p := map[string]any{"name": map[string]any{"type": "string", "title": "摄像头名称"}}
	for i, key := range cameraFields {
		label := []string{"接入点唯一编号", "摄像头 DID", "摄像头型号", "会话 User-Agent", "用户 ID", "会话 cUserId", "会话 deviceId", "服务令牌", "会话密钥"}[i]
		field := map[string]any{"type": "string", "title": label, "minLength": 1}
		if i >= 4 {
			field["format"] = "password"
		}
		p[key] = field
	}
	p["timeout_ms"] = map[string]any{"type": "integer", "title": "请求总超时（毫秒）", "minimum": 100, "maximum": 12000, "default": 10000}
	p["lookback_seconds"] = map[string]any{"type": "integer", "title": "统计窗口（秒）", "minimum": 30, "maximum": 86400, "default": 300}
	simulationProperties(p)
	return map[string]any{"type": "object", "required": cameraFields, "properties": p}
}
func parseConfig(cfg map[string]any) (cameraConfig, error) {
	var c cameraConfig
	var err error
	c.hosts, err = eventHosts(cfg)
	if err != nil {
		return c, err
	}
	fields := map[string]string{}
	for _, k := range cameraFields {
		s, _ := cfg[k].(string)
		if s == "" || len(s) > 8192 || strings.TrimSpace(s) != s || strings.ContainsAny(s, "\x00\r\n") {
			return c, fmt.Errorf("invalid %s", k)
		}
		fields[k] = s
	}
	c.did, c.model, c.agent, c.security = fields["did"], fields["model"], fields["user_agent"], fields["ssecurity"]
	c.name, _ = cfg["name"].(string)
	if c.name == "" {
		c.name = "摄像头 " + c.did
	}
	if !strings.Contains(c.model, ".camera.") || strings.Contains(c.model, "doorbell") {
		return c, errors.New("camera model required")
	}
	if id, ok := cfg["remote_id"]; ok && id != c.did {
		return c, errors.New("device mismatch")
	}
	secret, err := base64.StdEncoding.Strict().DecodeString(c.security)
	if err != nil || len(secret) < 16 || len(secret) > 64 {
		return c, errors.New("invalid session secret")
	}
	for _, pair := range [][2]string{{"serviceToken", fields["service_token"]}, {"yetAnotherServiceToken", fields["service_token"]}, {"userId", fields["user_id"]}, {"cUserId", fields["c_user_id"]}, {"PassportDeviceId", fields["device_id"]}, {"countryCode", "CN"}, {"locale", "zh_CN"}, {"channel", "MI_APP_STORE"}} {
		cookie := http.Cookie{Name: pair[0], Value: pair[1]}
		if cookie.Valid() != nil || strings.ContainsAny(cookie.Value, " ,") {
			return c, errors.New("invalid session cookie")
		}
		c.cookies = append(c.cookies, cookie)
	}
	option := func(k string, def, lo, hi int) (int, error) {
		raw, ok := cfg[k]
		if !ok {
			return def, nil
		}
		n, err := strconv.Atoi(fmt.Sprint(raw))
		if err != nil || n < lo || n > hi {
			return 0, fmt.Errorf("invalid %s", k)
		}
		return n, nil
	}
	ms, err := option("timeout_ms", 10000, 100, 12000)
	if err != nil {
		return c, err
	}
	c.timeout = time.Duration(ms) * time.Millisecond
	c.seconds, err = option("lookback_seconds", 300, 30, 86400)
	return c, err
}

type event struct {
	time     int64
	duration float64
	alarm    bool
}
type object = map[string]json.RawMessage

func integer(raw json.RawMessage) (int64, error) {
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return 0, invalidPage
	}
	return n.Int64()
}
func flag(raw json.RawMessage) (bool, error) {
	switch string(raw) {
	case "1", "true", "\"true\"", "\"1\"":
		return true, nil
	case "0", "false", "\"false\"", "\"0\"":
		return false, nil
	}
	return false, invalidPage
}
func parseEvent(obj object) (string, event, error) {
	var e event
	for _, k := range []string{"createTime", "time", "timestamp"} {
		if raw, has := obj[k]; has {
			e.time, _ = integer(raw)
			break
		}
	}
	if e.time <= 0 {
		return "", e, invalidPage
	}
	if e.time < 10000000000 {
		e.time *= 1000
	}
	d, err := numeric(obj["duration"])
	if err != nil || d < 0 || math.IsNaN(d) || math.IsInf(d, 0) {
		return "", e, invalidPage
	}
	e.duration = d
	e.alarm, err = flag(obj["isAlarm"])
	if err != nil {
		return "", e, err
	}
	var id, kind string
	if v, exists := obj["fileId"]; exists {
		if json.Unmarshal(v, &id) != nil {
			return "", e, invalidPage
		}
		if id != "" {
			return "file:" + id, e, nil
		}
	}
	if v, exists := obj["eventType"]; exists && json.Unmarshal(v, &kind) != nil {
		return "", e, invalidPage
	}
	return fmt.Sprintf("time:%d:%s", e.time, kind), e, nil
}

func (c cameraConfig) page(ctx context.Context, host string, begin, end int64) (object, error) {
	payload, _ := json.Marshal(map[string]string{"did": c.did, "model": c.model, "beginTime": fmt.Sprint(begin), "endTime": fmt.Sprint(end), "limit": "50", "doorBell": "false", "eventType": "Default", "needMerge": "true", "sortType": "DESC", "region": "CN", "language": "zh_CN"})
	nonce, err := nonceAt(time.Now())
	if err != nil {
		return nil, err
	}
	query, key := encryptedQuery(eventPath, string(payload), c.security, nonce)
	if query == nil {
		return nil, invalidPage
	}
	req, err := http.NewRequestWithContext(ctx, "GET", host+eventPath+"?"+query.Encode(), nil)
	if err != nil {
		return nil, invalidPage
	}
	for i := range c.cookies {
		req.AddCookie(&c.cookies[i])
	}
	req.Header.Set("User-Agent", c.agent)
	req.Header.Set("miot-encrypt-algorithm", "ENCRYPT-RC4")
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("camera service unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("camera service HTTP %d", resp.StatusCode)
	}
	raw, err := openPage(resp.Body, key)
	var envelope object
	if err != nil || json.Unmarshal(raw, &envelope) != nil {
		return nil, invalidPage
	}
	if value, ok := envelope["code"]; ok {
		code, err := integer(value)
		if err != nil || code != 0 {
			return nil, invalidPage
		}
	}
	if data, ok := envelope["data"]; ok {
		var content object
		if json.Unmarshal(data, &content) != nil || content == nil {
			return nil, invalidPage
		}
		return content, nil
	}
	return envelope, nil
}

func readEvents(ctx context.Context, c cameraConfig) (map[string]event, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	end := time.Now().UnixMilli()
	begin := end - int64(c.seconds)*1000
	cursor := end
	result := map[string]event{}
	hosts := c.hosts
	for i := 0; i < maxPages; i++ {
		var data object
		for _, h := range hosts {
			reply, err := c.page(ctx, h, begin, cursor)
			if err == nil {
				data = reply
				hosts = []string{h}
				break
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		raw, ok := data["thirdPartPlayUnits"]
		if !ok {
			raw = data["events"]
		}
		var rows []object
		if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 50 {
			return nil, invalidPage
		}
		for _, row := range rows {
			id, e, err := parseEvent(row)
			if err != nil || e.time < begin || e.time > end {
				return nil, invalidPage
			}
			if old, ok := result[id]; ok && old != e {
				return nil, invalidPage
			}
			result[id] = e
		}
		more, err := flag(data["isContinue"])
		if err != nil {
			return nil, err
		}
		if !more {
			return result, nil
		}
		next, err := integer(data["nextTime"])
		if err != nil || next < begin || next >= cursor || len(rows) == 0 {
			return nil, invalidPage
		}
		cursor = next
	}
	return nil, errors.New("event window exceeds page limit")
}
func Discover(ctx context.Context, cfg map[string]any) ([]Device, error) {
	c, err := parseConfig(cfg)
	if err != nil {
		return nil, err
	}
	if _, err := readEvents(ctx, c); err != nil {
		return nil, err
	}
	return []Device{{ID: c.did, Name: c.name, Description: c.model + " 云事件"}}, nil
}
func Collect(ctx context.Context, cfg map[string]any) (map[string]map[string]any, error) {
	c, err := parseConfig(cfg)
	if err != nil {
		return nil, err
	}
	entries, err := readEvents(ctx, c)
	if err != nil {
		return nil, err
	}
	alarms, total := 0, 0.0
	var latest event
	for _, e := range entries {
		if e.alarm {
			alarms++
		}
		total += e.duration
		if e.time > latest.time || e.time == latest.time && e.duration > latest.duration {
			latest = e
		}
	}
	if math.IsInf(total, 0) {
		return nil, invalidPage
	}
	m := map[string]any{"window_seconds": c.seconds, "event_count": len(entries), "alarm_count": alarms, "total_duration_seconds": total}
	if latest.time != 0 {
		m["latest_event_time_ms"] = latest.time
		m["latest_duration_seconds"] = latest.duration
	}
	return map[string]map[string]any{c.did: m}, nil
}

func numeric(raw json.RawMessage) (float64, error) {
	var n json.Number
	if json.Unmarshal(raw, &n) != nil {
		return 0, invalidPage
	}
	return n.Float64()
}
