// SPDX-License-Identifier: Apache-2.0
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
)

func encryptedQuery(path, text, security, nonce string) (url.Values, []byte) {
	secret, err := base64.StdEncoding.DecodeString(security)
	if err != nil {
		return nil, nil
	}
	q, key, _ := sealRequest("GET", path, secret, nonce, []byte(text))
	return q, key
}

const maxResponse = 2 << 20

var invalidPage = errors.New("invalid camera event page")

func bounded(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxResponse+1))
	if err != nil || len(data) > maxResponse {
		return nil, invalidPage
	}
	return data, nil
}
func openPage(r io.Reader, key []byte) ([]byte, error) {
	data, err := bounded(r)
	if err != nil || json.Valid(data) {
		return data, err
	}
	decoded, err := base64.StdEncoding.DecodeString(string(bytes.TrimSpace(data)))
	if err != nil {
		return nil, invalidPage
	}
	clear := rc4Transform(key, decoded)
	if !bytes.HasPrefix(clear, []byte{31, 139}) {
		return clear, nil
	}
	gz, err := gzip.NewReader(bytes.NewReader(clear))
	if err != nil {
		return nil, invalidPage
	}
	defer gz.Close()
	return bounded(gz)
}
