// SPDX-License-Identifier: Apache-2.0
package main

import (
	"crypto/rand"
	"crypto/rc4"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/url"
	"time"
)

// The existing service uses RC4-drop1024 and SHA-1 for wire compatibility.
func rc4Transform(key, data []byte) []byte {
	stream, err := rc4.NewCipher(key)
	if err != nil {
		return nil
	}
	var skip [1024]byte
	stream.XORKeyStream(skip[:], skip[:])
	out := make([]byte, len(data))
	stream.XORKeyStream(out, data)
	return out
}

func nonceAt(t time.Time) (string, error) {
	var minute [4]byte
	binary.BigEndian.PutUint32(minute[:], uint32(t.Unix()/60))
	prefix := make([]byte, 8, 12)
	if _, err := rand.Read(prefix); err != nil {
		return "", err
	}
	offset := 0
	for offset < 3 && minute[offset] == 0 {
		offset++
	}
	return base64.StdEncoding.EncodeToString(append(prefix, minute[offset:]...)), nil
}

func sealRequest(method, path string, secret []byte, nonce string, plain []byte) (url.Values, []byte, error) {
	b64 := base64.StdEncoding
	suffix, err := b64.DecodeString(nonce)
	if err != nil || len(suffix) < 9 || len(suffix) > 12 || len(secret) == 0 {
		return nil, nil, errors.New("invalid session parameters")
	}
	sum := sha256.New()
	sum.Write(secret)
	sum.Write(suffix)
	key := sum.Sum(nil)
	sign := func(fields string) string {
		h := sha1.Sum([]byte(method + "&" + path + "&" + fields + "&" + b64.EncodeToString(key)))
		return b64.EncodeToString(h[:])
	}
	encode := func(input []byte) string { return b64.EncodeToString(rc4Transform(key, input)) }
	data := encode(plain)
	digest := encode([]byte(sign("data=" + string(plain))))
	return url.Values{"data": {data}, "rc4_hash__": {digest}, "_nonce": {nonce}, "ssecurity": {b64.EncodeToString(secret)}, "signature": {sign("data=" + data + "&rc4_hash__=" + digest)}}, key, nil
}
