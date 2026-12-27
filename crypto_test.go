// SPDX-License-Identifier: GPL-3.0-only
package main

import (
	"encoding/base64"
	"testing"
	"time"
)

func TestProtocolKnownVector(t *testing.T) {
	// Independently computed using Python3 hashlib and live/sim.py's RC4 implementation.
	q, key := encryptedQuery(eventPath, "{}", "MDEyMzQ1Njc4OWFiY2RlZg==", "AAECAwQFBgcICQoL")
	if base64.StdEncoding.EncodeToString(key) != "16/CeTzC9IqVVbiZ01Hy/Qd8rtVo5ybLo+ph/Vvh52k=" || q.Get("data") != "5e8=" || q.Get("rc4_hash__") != "1aDipCi9slJKJGQFl7lbyt+ouav2UzWvCpbqhQ==" || q.Get("signature") != "6sN5ZM9kDXM0L0orGM+hAdHTPAc=" {
		t.Fatal("protocol signature vector mismatch")
	}
	nonce, err := nonceAt(time.UnixMilli(60000))
	if err != nil {
		t.Fatal(err)
	}
	b, err := base64.StdEncoding.DecodeString(nonce)
	if err != nil || len(b) != 9 || b[8] != 1 {
		t.Fatal("nonce minimal timestamp encoding mismatch")
	}
}
