package httpapi

import (
	"net/url"
	"regexp"
	"strings"

	"airoute/server/internal/guardrails"
)

// Secret scrubbing for anything that leaves the process or lands in a
// log: error messages (upstream client errors embed the full URL,
// including ?api_key=...), console lines, and activity records.

var (
	urlUserinfoPattern = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/@\s"']+@`)
	urlSecretQuery     = regexp.MustCompile(`(?i)([?&](?:api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token|token|secret|password|passwd|key|signature|sig)=)[^&\s"']+`)
)

// scrubSecrets masks credential shapes and URL-embedded credentials in
// free text.
func scrubSecrets(text string) string {
	if text == "" {
		return text
	}
	text = urlUserinfoPattern.ReplaceAllString(text, "${1}REDACTED@")
	text = urlSecretQuery.ReplaceAllString(text, "${1}REDACTED")
	masked, _ := guardrails.MaskCredentials(text, false)
	return masked
}

// scrubURLForDisplay removes userinfo and credential query values from
// a URL shown to clients or stored in logs.
func scrubURLForDisplay(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return scrubSecrets(raw)
	}
	parsed.User = nil
	query := parsed.Query()
	for name := range query {
		lower := strings.ToLower(name)
		for _, marker := range []string{"token", "secret", "password", "api_key", "apikey", "access_key", "auth", "key", "signature", "sig"} {
			if strings.Contains(lower, marker) {
				query.Set(name, "REDACTED")
				break
			}
		}
	}
	parsed.RawQuery = query.Encode()
	return parsed.String()
}
