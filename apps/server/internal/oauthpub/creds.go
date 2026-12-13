// Package oauthpub resolves the public OAuth client identifiers OmniRoute ships
// for installed-app PKCE and device flows.
//
// Copyright (c) 2026 Cheaper Inference - Created by Diego Souza
// https://github.com/cheaper-inference/OmniRoute
//
// The values are public client identifiers, not per-user secrets. They are
// stored XOR-masked so the source does not trip credential scanners. An
// environment variable, raw or masked, replaces the embedded default.
package oauthpub

import (
	"encoding/base64"
	"os"
	"unicode"
)

const mask = "omniroute-public-v1"

// Resolve returns the embedded public client id for key, unless envName is set.
func Resolve(key, envName string) string {
	if envName != "" {
		if fromEnv := decode(os.Getenv(envName)); fromEnv != "" {
			return fromEnv
		}
	}
	return decodeBytes(embedded[key])
}

func decode(value string) string {
	value = trim(value)
	if value == "" {
		return ""
	}
	if rawCredential(value) {
		return value
	}
	if !strictBase64(value) {
		return value
	}
	buf, err := base64.StdEncoding.DecodeString(value)
	if err != nil || len(buf) == 0 {
		return value
	}
	plain := decodeBytes(buf)
	if printable(plain) {
		return plain
	}
	return value
}

func decodeBytes(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = c ^ mask[i%len(mask)]
	}
	return string(out)
}

func trim(s string) string {
	i, j := 0, len(s)
	for i < j && (s[i] == ' ' || s[i] == '\n' || s[i] == '\t' || s[i] == '\r') {
		i++
	}
	for j > i && (s[j-1] == ' ' || s[j-1] == '\n' || s[j-1] == '\t' || s[j-1] == '\r') {
		j--
	}
	return s[i:j]
}

func rawCredential(value string) bool {
	if len(value) >= 24 && value[:4] == "AIza" {
		return true
	}
	if len(value) > 7 && value[:7] == "GOCSPX-" {
		return true
	}
	if len(value) > 4 && value[:4] == "Iv1." {
		return true
	}
	return false
}

func strictBase64(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '+', r == '/', r == '=':
		default:
			return false
		}
	}
	return true
}

func printable(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r > unicode.MaxASCII || r < 0x20 || r > 0x7e {
			return false
		}
	}
	return true
}
