// Copyright (C) 2026 Feiyu
// Copyright (C) 2026 ThingsPanel contributors
// SPDX-License-Identifier: GPL-3.0-only
// Modified: Go port of MiHomeHub MijiaCrypto.cs for authorized event-list reads.
package main

import (
	"crypto/rand"
	"crypto/rc4"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"net/url"
	"sort"
	"strings"
	"time"
)

func nonceAt(now time.Time) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	var stamp [8]byte
	binary.BigEndian.PutUint64(stamp[:], uint64(now.UnixMilli()/60000))
	i := 0
	for i < 7 && stamp[i] == 0 {
		i++
	}
	return base64.StdEncoding.EncodeToString(append(b, stamp[i:]...)), nil
}

func sign(method, path string, key []byte, params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := []string{method, path}
	for _, k := range keys {
		parts = append(parts, k+"="+params[k])
	}
	parts = append(parts, base64.StdEncoding.EncodeToString(key))
	h := sha1.Sum([]byte(strings.Join(parts, "&")))
	return base64.StdEncoding.EncodeToString(h[:])
}

// RC4-drop1024 is required by the existing service protocol; each value uses a fresh cipher.
func rc4Transform(key, data []byte) []byte {
	c, _ := rc4.NewCipher(key) // signedNonce is always a 32-byte SHA256 output.
	discard := make([]byte, 1024)
	c.XORKeyStream(discard, discard)
	out := make([]byte, len(data))
	c.XORKeyStream(out, data)
	return out
}

func encryptedQuery(path, data, security, nonce string) (url.Values, []byte) {
	s, _ := base64.StdEncoding.DecodeString(security)
	n, _ := base64.StdEncoding.DecodeString(nonce)
	h := sha256.Sum256(append(s, n...))
	key := h[:]
	plain := map[string]string{"data": data}
	plain["rc4_hash__"] = sign("GET", path, key, plain)
	enc := map[string]string{}
	for k, v := range plain {
		enc[k] = base64.StdEncoding.EncodeToString(rc4Transform(key, []byte(v)))
	}
	q := url.Values{"ssecurity": {security}, "_nonce": {nonce}, "signature": {sign("GET", path, key, enc)}}
	for k, v := range enc {
		q.Set(k, v)
	}
	return q, key
}
