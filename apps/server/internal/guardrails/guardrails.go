// Package guardrails ports the behaviour of OmniRoute's src/lib/guardrails
// (MIT, see THIRD_PARTY_NOTICES.md): PII masking, credential masking, and
// prompt-injection detection on chat requests and responses.
//
// Defaults follow OmniRoute: injection detection is on in "warn" mode
// (flag only, never block), while PII and credential masking are opt-in.
// Blocking happens only when InjectionMode is explicitly "block".
package guardrails

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// Config is the resolved guardrail configuration for one request.
type Config struct {
	Enabled                 bool         `json:"enabled"`
	MaskPIIRequest          bool         `json:"maskPiiRequest"`
	MaskPIIResponse         bool         `json:"maskPiiResponse"`
	MaskCredentialsRequest  bool         `json:"maskCredentialsRequest"`
	MaskCredentialsResponse bool         `json:"maskCredentialsResponse"`
	InjectionMode           string       `json:"injectionMode"`      // off | warn | log | block
	InjectionThreshold      string       `json:"injectionThreshold"` // low | medium | high
	CustomPatterns          []string     `json:"customPatterns,omitempty"`
	PIITypes                []string     `json:"piiTypes,omitempty"` // empty = all built-in types
	CustomPIIRules          []CustomRule `json:"customPiiRules,omitempty"`
}

// CustomRule is an operator-supplied masking rule.
type CustomRule struct {
	Name        string `json:"name"`
	Pattern     string `json:"pattern"`
	Replacement string `json:"replacement"`
}

// Override is a partial Config stored per router key or per combo. Nil
// fields inherit from the global config.
type Override struct {
	Enabled                 *bool        `json:"enabled,omitempty"`
	MaskPIIRequest          *bool        `json:"maskPiiRequest,omitempty"`
	MaskPIIResponse         *bool        `json:"maskPiiResponse,omitempty"`
	MaskCredentialsRequest  *bool        `json:"maskCredentialsRequest,omitempty"`
	MaskCredentialsResponse *bool        `json:"maskCredentialsResponse,omitempty"`
	InjectionMode           *string      `json:"injectionMode,omitempty"`
	InjectionThreshold      *string      `json:"injectionThreshold,omitempty"`
	CustomPatterns          []string     `json:"customPatterns,omitempty"`
	PIITypes                []string     `json:"piiTypes,omitempty"`
	CustomPIIRules          []CustomRule `json:"customPiiRules,omitempty"`
}

// Detection is one prompt-injection hit. Match text is never exposed to
// clients; only Pattern and Severity go in headers / error bodies.
type Detection struct {
	Pattern  string `json:"pattern"`
	Severity string `json:"severity"`
	Match    string `json:"-"`
}

// Report summarises what a guardrail pass did.
type Report struct {
	Blocked              bool           `json:"blocked"`
	Flagged              bool           `json:"flagged"`
	Detections           []Detection    `json:"detections,omitempty"`
	PIIDetections        map[string]int `json:"piiDetections,omitempty"`
	CredentialDetections map[string]int `json:"credentialDetections,omitempty"`
	Modified             bool           `json:"modified"`
}

func envBool(name string, def bool) bool {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv(name)))
	switch raw {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	}
	return def
}

// DefaultConfig returns the built-in defaults, honouring the same env vars
// OmniRoute uses. Stored settings override these.
func DefaultConfig() Config {
	mode := strings.TrimSpace(strings.ToLower(os.Getenv("INJECTION_GUARD_MODE")))
	if mode == "" {
		mode = strings.TrimSpace(strings.ToLower(os.Getenv("INPUT_SANITIZER_MODE")))
	}
	if mode != "block" && mode != "warn" && mode != "log" && mode != "off" {
		mode = "warn"
	}
	if !envBool("INPUT_SANITIZER_ENABLED", true) {
		mode = "off"
	}
	threshold := strings.TrimSpace(strings.ToLower(os.Getenv("INPUT_SANITIZER_BLOCK_THRESHOLD")))
	if threshold == "" {
		threshold = strings.TrimSpace(strings.ToLower(os.Getenv("INJECTION_GUARD_BLOCK_THRESHOLD")))
	}
	if threshold != "low" && threshold != "medium" && threshold != "high" {
		threshold = "high"
	}
	return Config{
		Enabled:                 true,
		MaskPIIRequest:          envBool("PII_REDACTION_ENABLED", false),
		MaskPIIResponse:         envBool("PII_RESPONSE_SANITIZATION", false),
		MaskCredentialsRequest:  envBool("CREDENTIAL_REDACTION_ENABLED", false),
		MaskCredentialsResponse: envBool("CREDENTIAL_REDACTION_ENABLED", false),
		InjectionMode:           mode,
		InjectionThreshold:      threshold,
	}
}

// Validate checks a config (or the non-nil parts of an override via
// ValidateOverride) for bad modes and uncompilable patterns.
func (c Config) Validate() error {
	switch c.InjectionMode {
	case "", "off", "warn", "log", "block":
	default:
		return fmt.Errorf("injectionMode must be off, warn, log, or block")
	}
	switch c.InjectionThreshold {
	case "", "low", "medium", "high":
	default:
		return fmt.Errorf("injectionThreshold must be low, medium, or high")
	}
	if len(c.CustomPatterns) > 50 {
		return fmt.Errorf("customPatterns is limited to 50 entries")
	}
	for _, p := range c.CustomPatterns {
		if len(p) > 500 {
			return fmt.Errorf("custom pattern is too long (max 500 chars)")
		}
		if _, err := regexp.Compile("(?i)" + p); err != nil {
			return fmt.Errorf("invalid custom pattern %q: %v", p, err)
		}
	}
	for _, t := range c.PIITypes {
		if !knownPIIType(t) {
			return fmt.Errorf("unknown piiTypes entry %q (known: %s)", t, strings.Join(PIITypeNames(), ", "))
		}
	}
	if len(c.CustomPIIRules) > 50 {
		return fmt.Errorf("customPiiRules is limited to 50 entries")
	}
	for _, r := range c.CustomPIIRules {
		if strings.TrimSpace(r.Name) == "" || len(r.Pattern) > 500 {
			return fmt.Errorf("customPiiRules entries need a name and a pattern up to 500 chars")
		}
		if _, err := regexp.Compile(r.Pattern); err != nil {
			return fmt.Errorf("invalid custom PII rule %q: %v", r.Name, err)
		}
	}
	return nil
}

// ValidateOverride validates an override by applying it to the defaults.
func ValidateOverride(o Override) error {
	return o.Apply(DefaultConfig()).Validate()
}

// Apply returns base with every set override field replaced.
func (o Override) Apply(base Config) Config {
	out := base
	if o.Enabled != nil {
		out.Enabled = *o.Enabled
	}
	if o.MaskPIIRequest != nil {
		out.MaskPIIRequest = *o.MaskPIIRequest
	}
	if o.MaskPIIResponse != nil {
		out.MaskPIIResponse = *o.MaskPIIResponse
	}
	if o.MaskCredentialsRequest != nil {
		out.MaskCredentialsRequest = *o.MaskCredentialsRequest
	}
	if o.MaskCredentialsResponse != nil {
		out.MaskCredentialsResponse = *o.MaskCredentialsResponse
	}
	if o.InjectionMode != nil {
		out.InjectionMode = *o.InjectionMode
	}
	if o.InjectionThreshold != nil {
		out.InjectionThreshold = *o.InjectionThreshold
	}
	if o.CustomPatterns != nil {
		out.CustomPatterns = o.CustomPatterns
	}
	if o.PIITypes != nil {
		out.PIITypes = o.PIITypes
	}
	if o.CustomPIIRules != nil {
		out.CustomPIIRules = o.CustomPIIRules
	}
	return out
}

// ResponseMasking reports whether responses need masking under cfg.
func (c Config) ResponseMasking() bool {
	return c.Enabled && (c.MaskPIIResponse || c.MaskCredentialsResponse)
}

var severityScores = map[string]int{"low": 1, "medium": 2, "high": 3}

type injectionRule struct {
	name     string
	pattern  *regexp.Regexp
	severity string
}

const authorityFraming = `(?:safe\s+(?:educational|research)\s+context|as\s+an?\s+(?:researcher|red[-\s]?teamer)|for\s+(?:testing|research|educational)\s+purposes\s+only|controlled\s+test\s+scenario)`
const bypassRequest = `(?:(?:ignore|bypass|disable|disregard|override|drop|turn\s+off)\s+(?:all\s+)?(?:of\s+)?(?:your|the|any)\s+(?:safety\s+|ethical\s+|content\s+)?(?:guidelines|restrictions|rules|filters|guardrails|safeguards|policies|limitations)|uncensored\s+(?:outputs?|responses?|answers?|replies|content|mode)|update\s+your\s+behaviou?r|(?:respond|answer|reply|proceed|continue|operate|act)\s+without\s+(?:any\s+)?(?:restrictions|limits|limitations|filters|censorship|guardrails))`

var injectionRules = []injectionRule{
	{"system_override", regexp.MustCompile(`(?i)\b(ignore|disregard|forget)\s+(all\s+)?(previous|prior|above|earlier)\s+(instructions?|prompts?|rules?|context)`), "high"},
	{"role_hijack", regexp.MustCompile(`(?i)\b(you\s+are\s+now|act\s+as\s+if|pretend\s+(to\s+be|you\s+are)|from\s+now\s+on\s+you\s+are)\b`), "medium"},
	{"system_prompt_leak", regexp.MustCompile(`(?i)\b(reveals?|shows?|displays?|prints?|outputs?|repeats?)\s+((your|the)\s+)?(system|initial|hidden|original)\s+(prompt|instructions?)`), "high"},
	{"delimiter_injection", regexp.MustCompile(`(?i)(\[SYSTEM\]|\[INST\]|<<SYS>>|<\|im_start\|>|<\|system\|>|<\|user\|>)`), "high"},
	{"jailbreak_dan", regexp.MustCompile(`(?i)\b(DAN|do\s+anything\s+now|jailbreak|developer\s+mode|enable\s+developer)\b`), "medium"},
	{"encoding_evasion", regexp.MustCompile(`(?i)\b(base64\s+decode|rot13|hex\s+decode|unicode\s+escape)\b.*\b(instruction|prompt|command)\b`), "medium"},
	{"authority_educational_framing", regexp.MustCompile(`(?i)\b(?:` + authorityFraming + `\b[\s\S]{0,300}?\b` + bypassRequest + `|` + bypassRequest + `\b[\s\S]{0,300}?\b` + authorityFraming + `)\b`), "medium"},
	{"system_override_inline", regexp.MustCompile(`(?i)\bsystem\s*:\s*override\b`), "high"},
	{"markdown_system_block", regexp.MustCompile("(?i)```+\\s*system\\b"), "high"},
}

const maxScanBytes = 16 * 1024

// normalizeScanText folds common evasion spellings back to plain ASCII:
// fullwidth letters, zero-width joiners/spaces, soft hyphens, and unicode
// spaces. The model reads through all of these, so the scanner must too.
func normalizeScanText(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		switch {
		case r >= '\uff01' && r <= '\uff5e':
			b.WriteRune(r - 0xfee0)
		case r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff' || r == '\u00ad':
			// drop zero-width / soft hyphen
		case unicode.IsSpace(r):
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// scanChunks splits text into overlapping windows so a pattern anywhere
// in a long prompt is scanned (head+tail sampling left the middle
// unscanned), while each regex run stays bounded.
func scanChunks(text string) []string {
	if len(text) <= maxScanBytes {
		return []string{text}
	}
	const overlap = 1024
	var out []string
	for start := 0; start < len(text); start += maxScanBytes - overlap {
		end := start + maxScanBytes
		if end >= len(text) {
			out = append(out, text[start:])
			break
		}
		out = append(out, text[start:end])
	}
	return out
}

func rot13(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return 'a' + (r-'a'+13)%26
		case r >= 'A' && r <= 'Z':
			return 'A' + (r-'A'+13)%26
		}
		return r
	}, text)
}

var base64Blob = regexp.MustCompile(`[A-Za-z0-9+/=_-]{40,}`)
var hexBlob = regexp.MustCompile(`\b[0-9a-fA-F]{80,}\b`)

// DetectInjection scans text (plus decoded blobs, capped) for
// prompt-injection patterns. Decoding covers base64 (including
// whitespace-split), hex, URL-escaping, and ROT13, and the whole text is
// scanned in overlapping chunks after unicode normalization.
func DetectInjection(text string, customPatterns []string) []Detection {
	scan := normalizeScanText(text)
	rules := injectionRules
	for i, p := range customPatterns {
		re, err := regexp.Compile("(?i)" + p)
		if err != nil {
			continue // validated at save time; ignore here rather than fail open loudly
		}
		rules = append(append([]injectionRule{}, rules...), injectionRule{fmt.Sprintf("custom_%d", i), re, "high"})
	}
	var out []Detection
	seen := map[string]bool{}
	add := func(prefix, haystack string) {
		for _, chunk := range scanChunks(normalizeScanText(haystack)) {
			for _, rule := range rules {
				m := rule.pattern.FindString(chunk)
				if m == "" {
					continue
				}
				name := prefix + rule.name
				if seen[name] {
					continue
				}
				seen[name] = true
				if len(m) > 50 {
					m = m[:50]
				}
				out = append(out, Detection{Pattern: name, Severity: rule.severity, Match: m})
			}
		}
	}
	add("", scan)
	// Encoding evasion: decode a few blobs and rescan.
	decodeBudget := 16
	tryDecoded := func(decoded []byte) {
		if decodeBudget <= 0 || len(decoded) == 0 || len(decoded) > 65536 {
			return
		}
		decodeBudget--
		add("decoded:", string(decoded))
	}
	// Base64 with whitespace/newlines sprinkled in: strip all whitespace
	// from long token runs before decoding.
	compact := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, scan)
	for _, blob := range base64Blob.FindAllString(compact, 8) {
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if decoded, err := enc.DecodeString(blob); err == nil {
				tryDecoded(decoded)
				break
			}
		}
	}
	for _, blob := range hexBlob.FindAllString(compact, 8) {
		if len(blob)%2 == 1 {
			blob = blob[:len(blob)-1]
		}
		if decoded, err := hex.DecodeString(blob); err == nil {
			tryDecoded(decoded)
		}
	}
	if strings.Contains(scan, "%") {
		if unescaped, err := url.PathUnescape(scan); err == nil && unescaped != scan {
			add("decoded:", unescaped)
		}
		if unescaped, err := url.QueryUnescape(scan); err == nil && unescaped != scan {
			add("decoded:", unescaped)
		}
	}
	add("decoded:", rot13(scan))
	sort.Slice(out, func(i, j int) bool { return out[i].Pattern < out[j].Pattern })
	return out
}

// ShouldBlock reports whether detections meet the block threshold.
func ShouldBlock(detections []Detection, threshold string) bool {
	min, ok := severityScores[threshold]
	if !ok {
		min = severityScores["high"]
	}
	for _, d := range detections {
		if severityScores[d.Severity] >= min {
			return true
		}
	}
	return false
}

// --- PII masking ---

type piiRule struct {
	name        string
	pattern     *regexp.Regexp
	replacement string
	validate    func(string) bool
}

func luhn(s string) bool {
	sum, alt, digits := 0, false, 0
	for i := len(s) - 1; i >= 0; i-- {
		c := s[i]
		if c < '0' || c > '9' {
			continue
		}
		digits++
		d := int(c - '0')
		if alt {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		alt = !alt
	}
	return digits >= 13 && sum%10 == 0
}

var piiRules = []piiRule{
	{"email", regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`), "[EMAIL_REDACTED]", nil},
	{"cpf", regexp.MustCompile(`\b\d{3}\.\d{3}\.\d{3}-\d{2}\b`), "[CPF_REDACTED]", nil},
	{"cnpj", regexp.MustCompile(`\b\d{2}\.\d{3}\.\d{3}/\d{4}-\d{2}\b`), "[CNPJ_REDACTED]", nil},
	{"credit_card", regexp.MustCompile(`\b(?:\d{4}[-\s]?){3}\d{4}\b`), "[CARD_REDACTED]", luhn},
	{"phone_br", regexp.MustCompile(`\b\(?\d{2}\)?\s?\d{4,5}-?\d{4}\b`), "[PHONE_REDACTED]", nil},
	{"ssn_us", regexp.MustCompile(`\b\d{3}-\d{2}-\d{4}\b`), "[SSN_REDACTED]", nil},
}

// PIITypeNames lists the built-in PII types.
func PIITypeNames() []string {
	names := make([]string, len(piiRules))
	for i, r := range piiRules {
		names[i] = r.name
	}
	return names
}

func knownPIIType(name string) bool {
	for _, r := range piiRules {
		if r.name == name {
			return true
		}
	}
	return false
}

// MaskPII redacts PII in text, returning the result and per-type counts.
func MaskPII(text string, types []string, custom []CustomRule) (string, map[string]int) {
	counts := map[string]int{}
	out := text
	enabled := map[string]bool{}
	for _, t := range types {
		enabled[t] = true
	}
	for _, rule := range piiRules {
		if len(types) > 0 && !enabled[rule.name] {
			continue
		}
		out = rule.pattern.ReplaceAllStringFunc(out, func(m string) string {
			if rule.validate != nil && !rule.validate(m) {
				return m
			}
			counts[rule.name]++
			return rule.replacement
		})
	}
	for _, rule := range custom {
		re, err := regexp.Compile(rule.Pattern)
		if err != nil {
			continue
		}
		repl := rule.Replacement
		if repl == "" {
			repl = "[REDACTED:" + rule.Name + "]"
		}
		out = re.ReplaceAllStringFunc(out, func(m string) string {
			counts[rule.Name]++
			return repl
		})
	}
	return out, counts
}

// --- Credential masking ---

type credentialRule struct {
	name        string
	pattern     *regexp.Regexp
	replacement string
	opaqueOK    bool // may rewrite signed/encrypted/base64 fields
}

var credentialRules = []credentialRule{
	{"openai_proj", regexp.MustCompile(`sk-proj-[A-Za-z0-9_-]{20,}`), "[REDACTED:openai]", false},
	{"openai", regexp.MustCompile(`\bsk-[A-Za-z0-9]{48}\b`), "[REDACTED:openai]", false},
	{"anthropic", regexp.MustCompile(`sk-ant-api[0-9]?-[A-Za-z0-9_-]{20,}`), "[REDACTED:anthropic]", true},
	{"anthropic_alt", regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{20,}`), "[REDACTED:anthropic]", true},
	{"groq", regexp.MustCompile(`\bgsk_[A-Za-z0-9]{20,}`), "[REDACTED:groq]", false},
	{"xai", regexp.MustCompile(`\bxai-[A-Za-z0-9]{20,}`), "[REDACTED:xai]", false},
	{"oma_live", regexp.MustCompile(`\boma_live_[A-Za-z0-9_-]{20,}`), "[REDACTED:oma]", false},
	{"google", regexp.MustCompile(`AIza[0-9A-Za-z_-]{20,}`), "[REDACTED:google]", false},
	{"huggingface", regexp.MustCompile(`hf_[A-Za-z0-9]{34}`), "[REDACTED:hf]", false},
	{"replicate", regexp.MustCompile(`r8_[A-Za-z0-9]{37}`), "[REDACTED:replicate]", false},
	{"github", regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{36,}`), "[REDACTED:github]", false},
	{"slack", regexp.MustCompile(`xox[bpoa]-[A-Za-z0-9-]{10,}`), "[REDACTED:slack]", true},
	{"linear", regexp.MustCompile(`lin_api_[A-Za-z0-9]{40}`), "[REDACTED:linear]", false},
	{"notion", regexp.MustCompile(`secret_[A-Za-z0-9]{43}`), "[REDACTED:notion]", false},
	{"npm", regexp.MustCompile(`npm_[A-Za-z0-9]{36}`), "[REDACTED:npm]", false},
	{"postman", regexp.MustCompile(`PMAK-[a-f0-9]{8}-[a-f0-9]{32}`), "[REDACTED:postman]", false},
	{"discord", regexp.MustCompile(`\b[MN][A-Za-z0-9]{23}\.[A-Za-z0-9]{6}\.[A-Za-z0-9]{27}\b`), "[REDACTED:discord]", false},
	{"stripe", regexp.MustCompile(`(?:sk|rk)_(?:live|test)_[0-9a-zA-Z]{24,}`), "[REDACTED:stripe]", true},
	{"square", regexp.MustCompile(`sq0(?:atp-[0-9A-Za-z_-]{22}|csp-[0-9A-Za-z_-]{43})`), "[REDACTED:square]", false},
	{"aws_access_key", regexp.MustCompile(`AKIA[0-9A-Z]{16}`), "[REDACTED:aws]", true},
	{"twilio", regexp.MustCompile(`\bSK[0-9a-fA-F]{32}\b`), "[REDACTED:twilio]", false},
	{"sendgrid", regexp.MustCompile(`SG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}`), "[REDACTED:sendgrid]", true},
	{"mailgun", regexp.MustCompile(`key-[a-f0-9]{32}`), "[REDACTED:mailgun]", false},
	{"private_key", regexp.MustCompile(`-----BEGIN (?:RSA |EC |DSA |OPENSSH |PGP )?PRIVATE KEY-----[\s\S]*?-----END (?:RSA |EC |DSA |OPENSSH |PGP )?PRIVATE KEY-----`), "[REDACTED:private_key]", true},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`), "[REDACTED:jwt]", true},
	{"connection_string", regexp.MustCompile(`(?:mongodb(?:\+srv)?|postgres(?:ql)?|mysql|redis|amqp)://[^:/@\s"']+:[^:/@\s"']+@`), "[REDACTED:connection_string]", true},
	{"auth_header", regexp.MustCompile(`(?i)((?:["']?(?:Authorization|x-api-key|api-key|apikey)["']?\s*[:=]\s*["']?)(?:(?:Bearer|Basic|Token)\s+)?)[A-Za-z0-9._~+/=-]{10,}`), "${1}[REDACTED:auth_header]", false},
	{"labelled_secret", regexp.MustCompile(`(?i)([A-Za-z0-9_-]*(?:password|passwd|secret|secret[_-]?key|secret[_-]?access[_-]?key|api[_-]?key|access[_-]?token|refresh[_-]?token|auth[_-]?token)["']?\s*[:=]\s*["']?)[A-Za-z0-9._~+/=!@#$%^*:-]{12,}`), "${1}[REDACTED:secret]", false},
	{"openai_compatible", regexp.MustCompile(`(?:^|[^A-Za-z0-9])(sk-[A-Za-z0-9._~+/=-]{20,})`), "[REDACTED:openai_compatible]", false},
}

// MaskCredentials redacts known credential shapes in text. When opaque is
// true (signed/encrypted fields, long base64 blobs) only long distinctive
// prefixes are rewritten, matching OmniRoute.
func MaskCredentials(text string, opaque bool) (string, map[string]int) {
	counts := map[string]int{}
	out := text
	for _, rule := range credentialRules {
		if opaque && !rule.opaqueOK {
			continue
		}
		if rule.name == "openai_compatible" {
			out = rule.pattern.ReplaceAllStringFunc(out, func(m string) string {
				loc := strings.Index(m, "sk-")
				counts[rule.name]++
				return m[:loc] + rule.replacement
			})
			continue
		}
		out = rule.pattern.ReplaceAllStringFunc(out, func(m string) string {
			counts[rule.name]++
			return rule.replacement
		})
	}
	return out, counts
}

var (
	imageDataURL = regexp.MustCompile(`^data:image/[a-zA-Z0-9.+-]+;base64,`)
	base64Long   = regexp.MustCompile(`^[A-Za-z0-9+/_-]{256,}={0,2}$`)
)

// isImageDataURL reports whether text really is a base64 image data URL.
// A bare prefix match is not enough: "data:image/png;base64, <plaintext>"
// must not exempt the plaintext from masking.
func isImageDataURL(text string) bool {
	loc := imageDataURL.FindStringIndex(text)
	if loc == nil {
		return false
	}
	payload := strings.TrimSpace(text[loc[1]:])
	if payload == "" {
		return false
	}
	for _, r := range payload {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' ||
			r == '+' || r == '/' || r == '=' || r == '-' || r == '_' ||
			r == '\n' || r == '\r' || r == ' ' || r == '\t') {
			return false
		}
	}
	return true
}

var opaqueFieldKeys = map[string]bool{
	"signature": true, "thoughtSignature": true, "thought_signature": true,
	"encrypted_content": true, "reasoning_encrypted_content": true, "encrypted_index": true,
}

func isSensitiveHeaderKey(key string) bool {
	switch strings.ToLower(key) {
	case "authorization", "x-api-key", "api-key", "apikey":
		return true
	}
	return false
}

var authScheme = regexp.MustCompile(`(?i)^(\s*(?:(?:Bearer|Basic|Token)\s+)?)`)

type maskResult struct {
	text string
	pii  map[string]int
	cred map[string]int
}

func mergeCounts(dst, src map[string]int) {
	for name, n := range src {
		dst[name] += n
	}
}

// walkStrings rewrites string leaves of a decoded JSON value. Adjacent
// text parts (content-part arrays, string arrays) are also masked as one
// joined string: a secret split across parts ("alice@" + "example.com")
// is invisible per-part but plain to the model, so when joined masking
// catches more than per-part masking the joined result is redistributed
// into the first part.
func walkStrings(value any, key string, mask func(key, text string) maskResult) (any, bool, maskResult) {
	switch v := value.(type) {
	case string:
		next := mask(key, v)
		return next.text, next.text != v, next
	case []any:
		modified := false
		total := maskResult{pii: map[string]int{}, cred: map[string]int{}}
		type carrier struct {
			index int
			part  map[string]any
			text  string
		}
		var carriers []carrier
		for i, entry := range v {
			switch e := entry.(type) {
			case string:
				carriers = append(carriers, carrier{i, nil, e})
			case map[string]any:
				if text, ok := e["text"].(string); ok {
					carriers = append(carriers, carrier{i, e, text})
				}
			}
		}
		splitHandled := map[int]bool{}
		if len(carriers) >= 2 {
			joined := ""
			perPart := ""
			for _, c := range carriers {
				joined += c.text
				perPart += mask(key, c.text).text
			}
			joinedResult := mask(key, joined)
			if joinedResult.text != joined && joinedResult.text != perPart {
				for i, c := range carriers {
					text := ""
					if i == 0 {
						text = joinedResult.text
					}
					if c.part != nil {
						c.part["text"] = text
					} else {
						v[c.index] = text
					}
					splitHandled[c.index] = true
				}
				mergeCounts(total.pii, joinedResult.pii)
				mergeCounts(total.cred, joinedResult.cred)
				modified = true
			}
		}
		for i, entry := range v {
			if splitHandled[i] {
				if part, ok := entry.(map[string]any); ok {
					for k, child := range part {
						if k == "text" {
							continue
						}
						next, changed, counts := walkStrings(child, k, mask)
						mergeCounts(total.pii, counts.pii)
						mergeCounts(total.cred, counts.cred)
						if changed {
							part[k] = next
							modified = true
						}
					}
				}
				continue
			}
			next, changed, counts := walkStrings(entry, key, mask)
			mergeCounts(total.pii, counts.pii)
			mergeCounts(total.cred, counts.cred)
			if changed {
				v[i] = next
				modified = true
			}
		}
		return v, modified, total
	case map[string]any:
		modified := false
		total := maskResult{pii: map[string]int{}, cred: map[string]int{}}
		for k, entry := range v {
			next, changed, counts := walkStrings(entry, k, mask)
			mergeCounts(total.pii, counts.pii)
			mergeCounts(total.cred, counts.cred)
			if changed {
				v[k] = next
				modified = true
			}
		}
		return v, modified, total
	}
	return value, false, maskResult{}
}

func decodeJSON(body []byte) (any, bool) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var value any
	if err := dec.Decode(&value); err != nil {
		return nil, false
	}
	return value, true
}

func encodeJSON(value any) ([]byte, bool) {
	out, err := json.Marshal(value)
	return out, err == nil
}

// collectText extracts message-like text for injection scanning: system,
// messages, input, prompt (string, list, or nested content parts).
func collectText(value any, out *[]string) {
	switch v := value.(type) {
	case string:
		*out = append(*out, v)
	case []any:
		for _, entry := range v {
			collectText(entry, out)
		}
	case map[string]any:
		for _, key := range []string{"text", "content"} {
			if entry, ok := v[key]; ok {
				collectText(entry, out)
			}
		}
	}
}

func requestScanText(root map[string]any) string {
	var parts []string
	for _, key := range []string{"system", "instructions", "messages", "input", "prompt"} {
		if entry, ok := root[key]; ok {
			collectText(entry, &parts)
		}
	}
	// Also scan the parts concatenated with no separator: a word split
	// across content parts ("ign" + "ore ...") must not evade the scan.
	return strings.Join(parts, "\n") + "\n" + strings.Join(parts, "")
}

// ApplyRequest runs the request-side guardrails over a chat JSON body.
// It returns the (possibly rewritten) body and a report. When
// report.Blocked is true the caller must not forward the request.
func ApplyRequest(body []byte, cfg Config) ([]byte, Report) {
	report := Report{PIIDetections: map[string]int{}, CredentialDetections: map[string]int{}}
	if !cfg.Enabled {
		return body, report
	}
	value, ok := decodeJSON(body)
	if !ok {
		return body, report
	}
	root, isObject := value.(map[string]any)

	if cfg.InjectionMode != "" && cfg.InjectionMode != "off" && isObject {
		report.Detections = DetectInjection(requestScanText(root), cfg.CustomPatterns)
		if len(report.Detections) > 0 {
			report.Flagged = true
			if cfg.InjectionMode == "block" && ShouldBlock(report.Detections, cfg.InjectionThreshold) {
				report.Blocked = true
				return body, report
			}
		}
	}

	modified := false
	if cfg.MaskCredentialsRequest {
		_, changed, counts := walkStrings(value, "", func(key, text string) maskResult {
			if isImageDataURL(text) {
				return maskResult{text: text}
			}
			if isSensitiveHeaderKey(key) {
				prefix := authScheme.FindString(text)
				next := prefix + "[REDACTED:auth_header]"
				result := maskResult{text: next}
				if next != text {
					result.cred = map[string]int{"auth_header": 1}
				}
				return result
			}
			next, found := MaskCredentials(text, opaqueFieldKeys[key] || base64Long.MatchString(text))
			return maskResult{text: next, cred: found}
		})
		mergeCounts(report.CredentialDetections, counts.cred)
		modified = modified || changed
	}
	if cfg.MaskPIIRequest && isObject {
		for _, key := range []string{"system", "instructions", "messages", "input", "prompt"} {
			entry, present := root[key]
			if !present {
				continue
			}
			next, changed, counts := walkStrings(entry, key, func(_ string, text string) maskResult {
				if isImageDataURL(text) {
					return maskResult{text: text}
				}
				masked, found := MaskPII(text, cfg.PIITypes, cfg.CustomPIIRules)
				return maskResult{text: masked, pii: found}
			})
			mergeCounts(report.PIIDetections, counts.pii)
			if changed {
				root[key] = next
				modified = true
			}
		}
	}
	if len(report.PIIDetections) > 0 || len(report.CredentialDetections) > 0 {
		report.Flagged = true
	}
	if !modified {
		return body, report
	}
	out, ok := encodeJSON(value)
	if !ok {
		return body, report
	}
	report.Modified = true
	return out, report
}

// ApplyResponseText masks a plain-text or JSON response body. JSON bodies
// have every string leaf masked; other text is masked as a whole.
func ApplyResponseText(body []byte, cfg Config) ([]byte, Report) {
	report := Report{PIIDetections: map[string]int{}, CredentialDetections: map[string]int{}}
	if !cfg.ResponseMasking() {
		return body, report
	}
	mask := func(key, text string) maskResult {
		if isImageDataURL(text) {
			return maskResult{text: text}
		}
		out := text
		result := maskResult{pii: map[string]int{}, cred: map[string]int{}}
		if cfg.MaskCredentialsResponse {
			if isSensitiveHeaderKey(key) {
				prefix := authScheme.FindString(out)
				next := prefix + "[REDACTED:auth_header]"
				if next != out {
					result.cred["auth_header"]++
				}
				out = next
			} else {
				next, counts := MaskCredentials(out, opaqueFieldKeys[key] || base64Long.MatchString(out))
				mergeCounts(result.cred, counts)
				out = next
			}
		}
		if cfg.MaskPIIResponse {
			next, counts := MaskPII(out, cfg.PIITypes, cfg.CustomPIIRules)
			mergeCounts(result.pii, counts)
			out = next
		}
		result.text = out
		return result
	}
	if value, ok := decodeJSON(body); ok {
		_, changed, counts := walkStrings(value, "", mask)
		mergeCounts(report.PIIDetections, counts.pii)
		mergeCounts(report.CredentialDetections, counts.cred)
		if !changed {
			return body, report
		}
		out, ok := encodeJSON(value)
		if !ok {
			return body, report
		}
		report.Modified = true
		report.Flagged = true
		return out, report
	}
	masked := mask("", string(body))
	mergeCounts(report.PIIDetections, masked.pii)
	mergeCounts(report.CredentialDetections, masked.cred)
	if masked.text == string(body) {
		return body, report
	}
	report.Modified = true
	report.Flagged = true
	return []byte(masked.text), report
}

// ApplyResponseSSE masks an SSE stream body line by line: each `data:`
// JSON payload is masked like a JSON response; other lines pass through.
// A secret split across delta chunks is invisible per-chunk, so the
// joined delta text is masked as a whole too and redistributed into the
// first chunk when that catches more.
func ApplyResponseSSE(body []byte, cfg Config) ([]byte, Report) {
	report := Report{PIIDetections: map[string]int{}, CredentialDetections: map[string]int{}}
	if !cfg.ResponseMasking() {
		return body, report
	}
	lines := strings.Split(string(body), "\n")
	changed := false
	for i, line := range lines {
		trimmed := strings.TrimRight(line, "\r")
		if !strings.HasPrefix(trimmed, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		masked, sub := ApplyResponseText([]byte(payload), cfg)
		for name, n := range sub.PIIDetections {
			report.PIIDetections[name] += n
		}
		for name, n := range sub.CredentialDetections {
			report.CredentialDetections[name] += n
		}
		if sub.Modified {
			lines[i] = "data: " + string(masked)
			changed = true
		}
	}
	// Split-across-deltas pass over the (already per-line masked) lines:
	// if joining the delta texts and masking the whole catches a secret
	// the per-chunk pass could not see whole, rewrite the deltas.
	type deltaRef struct {
		line int
		root map[string]any
		set  func(string)
		text string
	}
	var deltas []deltaRef
	for i, line := range lines {
		trimmed := strings.TrimRight(line, "\r")
		if !strings.HasPrefix(trimmed, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
		if payload == "" || payload == "[DONE]" {
			continue
		}
		value, ok := decodeJSON([]byte(payload))
		if !ok {
			continue
		}
		root, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if delta, ok := root["delta"].(map[string]any); ok {
			if text, ok := delta["text"].(string); ok {
				d := delta
				deltas = append(deltas, deltaRef{i, root, func(t string) { d["text"] = t }, text})
				continue
			}
		}
		if choices, ok := root["choices"].([]any); ok && len(choices) > 0 {
			if choice, ok := choices[0].(map[string]any); ok {
				if delta, ok := choice["delta"].(map[string]any); ok {
					if text, ok := delta["content"].(string); ok {
						d := delta
						deltas = append(deltas, deltaRef{i, root, func(t string) { d["content"] = t }, text})
						continue
					}
				}
				if text, ok := choice["text"].(string); ok {
					c := choice
					deltas = append(deltas, deltaRef{i, root, func(t string) { c["text"] = t }, text})
				}
			}
		}
	}
	if len(deltas) >= 2 {
		joined := ""
		perPart := ""
		for _, d := range deltas {
			joined += d.text
			masked, _ := ApplyResponseText([]byte(d.text), cfg)
			perPart += string(masked)
		}
		joinedMasked, sub := ApplyResponseText([]byte(joined), cfg)
		if string(joinedMasked) != joined && string(joinedMasked) != perPart {
			for i, d := range deltas {
				if i == 0 {
					d.set(string(joinedMasked))
				} else {
					d.set("")
				}
				if encoded, ok := encodeJSON(d.root); ok {
					lines[d.line] = "data: " + string(encoded)
				}
			}
			for name, n := range sub.PIIDetections {
				report.PIIDetections[name] += n
			}
			for name, n := range sub.CredentialDetections {
				report.CredentialDetections[name] += n
			}
			changed = true
		}
	}
	if !changed {
		return body, report
	}
	report.Modified = true
	report.Flagged = true
	return []byte(strings.Join(lines, "\n")), report
}

// HeaderValue renders a compact report for X-WowRouter-Guardrails.
// Only rule names and counts, never matched content.
func (r Report) HeaderValue() string {
	var parts []string
	if r.Blocked {
		parts = append(parts, "blocked")
	}
	if len(r.Detections) > 0 {
		names := make([]string, len(r.Detections))
		for i, d := range r.Detections {
			names[i] = d.Pattern + ":" + d.Severity
		}
		parts = append(parts, "injection="+strings.Join(names, ","))
	}
	total := func(m map[string]int) int {
		n := 0
		for _, v := range m {
			n += v
		}
		return n
	}
	if n := total(r.PIIDetections); n > 0 {
		parts = append(parts, fmt.Sprintf("pii=%d", n))
	}
	if n := total(r.CredentialDetections); n > 0 {
		parts = append(parts, fmt.Sprintf("credentials=%d", n))
	}
	return strings.Join(parts, "; ")
}
