package store

import (
	"encoding/json"
	"errors"
	"strings"
)

func (p Provider) headersJSON() string {
	if len(p.CustomHeaders) == 0 {
		return ""
	}
	raw, err := json.Marshal(p.CustomHeaders)
	if err != nil {
		return ""
	}
	return string(raw)
}

func decodeHeaders(raw string) map[string]string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "{}" {
		return nil
	}
	var parsed map[string]string
	if json.Unmarshal([]byte(raw), &parsed) != nil {
		return nil
	}
	cleaned, err := cleanHeaders(parsed)
	if err != nil {
		return nil
	}
	return cleaned
}

func cleanHeaders(in map[string]string) (map[string]string, error) {
	if len(in) == 0 {
		return map[string]string{}, nil
	}
	if len(in) > 32 {
		return nil, errors.New("at most 32 custom headers")
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			continue
		}
		if strings.ContainsAny(key, "\r\n:") || strings.ContainsAny(value, "\r\n") {
			return nil, errors.New("header names and values cannot contain new lines")
		}
		switch strings.ToLower(key) {
		case "host", "content-length", "transfer-encoding":
			return nil, errors.New("that header is reserved")
		}
		if len(key) > 80 || len(value) > 512 {
			return nil, errors.New("header is too long")
		}
		out[key] = value
	}
	return out, nil
}
