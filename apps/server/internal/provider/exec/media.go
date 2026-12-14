package exec

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"airoute/server/internal/oauthpub"
)

// Media generation for providers whose API is not OpenAI-shaped:
// RenderHour (async job API for image/video) and Adobe Firefly (3P
// generate-async + poll). Neither has a chat surface; Chat() refuses them
// with a pointer to the images endpoint, as OmniRoute does.

var renderhourImageModels = []string{
	"nano-banana-pro", "nano-banana-2.1", "nano-banana-2", "gpt-image-2",
	"seedream-5.0-pro", "seedream-5.0-flash", "flux-3-image", "flux-2-pro",
	"grok-imagine-image-2.0", "z-image", "recraft-v4.1",
}

var renderhourVideoModels = []string{
	"seedance-2.5", "seedance-2.0", "seedance-2.0-fast", "seedance-2.0-mini",
	"kling-3.0", "kling-3.0-turbo", "veo-3.1", "grok-imagine-video-1.5",
	"grok-imagine-video-1.5-lite", "happyhorse-1.1", "gemini-omni-flash",
	"flux-3-video", "flux-3-max", "wan-3.0", "minimax-h3", "hailuo-2.3",
}

var fireflyImageModels = []string{
	"nano-banana-pro", "nano-banana", "nano-banana-2", "gpt-image-2",
	"gpt-image-1.5", "flux-2", "flux-pro", "flux-ultra",
	"seedream-4", "seedream-5-lite", "runway-gen4-image",
}

// MediaResult is a finished media generation in OpenAI shape.
type MediaResult struct {
	Status  int
	Payload []byte // {"created":...,"data":[{"url":...}]}
}

// GenerateMedia runs one image or video generation. kind is "image" or
// "video". image is an optional reference image as a data URI or base64.
func GenerateMedia(ctx context.Context, slug, model, secret, prompt, size, image string, n int, kind string) (MediaResult, error) {
	switch slug {
	case "renderhour":
		return renderhourMedia(ctx, model, secret, prompt, size, image, n, kind)
	case "adobe-firefly":
		if kind == "video" {
			return MediaResult{Status: http.StatusBadRequest}, fmt.Errorf(
				"adobe-firefly video generation is not wired in WowRouter yet; use an image model on POST /v1/images/generations")
		}
		return fireflyImage(ctx, model, secret, prompt, size, image)
	}
	return MediaResult{}, fmt.Errorf("no media executor for %s", slug)
}

func mediaPayload(urls []string) []byte {
	data := make([]map[string]string, 0, len(urls))
	for _, item := range urls {
		data = append(data, map[string]string{"url": item})
	}
	payload, _ := json.Marshal(map[string]any{
		"created": time.Now().Unix(), "data": data,
	})
	return payload
}

// --- RenderHour ---

const renderhourBase = "https://renderhour.com"

var renderhourImageRatios = []string{"1:1", "3:4", "4:3", "4:5", "9:16", "16:9"}
var renderhourVideoRatios = []string{"16:9", "9:16", "1:1"}

func renderhourAspectRatio(size string, ratios []string) string {
	match := regexp.MustCompile(`^(\d+)\s*[x×:]\s*(\d+)$`).FindStringSubmatch(strings.TrimSpace(size))
	if match == nil {
		return ""
	}
	width, _ := strconv.ParseFloat(match[1], 64)
	height, _ := strconv.ParseFloat(match[2], 64)
	if width <= 0 || height <= 0 {
		return ""
	}
	// A bare ratio like 16:9 is already a ratio; pixel sizes map to nearest.
	target := math.Log(width / height)
	best := ""
	bestDistance := math.Inf(1)
	for _, ratio := range ratios {
		parts := strings.Split(ratio, ":")
		rw, _ := strconv.ParseFloat(parts[0], 64)
		rh, _ := strconv.ParseFloat(parts[1], 64)
		distance := math.Abs(math.Log(rw/rh) - target)
		if distance < bestDistance {
			bestDistance = distance
			best = ratio
		}
	}
	return best
}

type renderhourJob struct {
	ID            string `json:"id"`
	Status        string `json:"status"`
	FailureReason string `json:"failure_reason"`
	Outputs       []struct {
		AssetID     string `json:"asset_id"`
		ContentType string `json:"content_type"`
		URL         string `json:"url"`
	} `json:"outputs"`
}

func renderhourMedia(ctx context.Context, model, secret, prompt, size, image string, n int, kind string) (MediaResult, error) {
	token := accessToken(secret)
	if token == "" {
		return MediaResult{Status: http.StatusUnauthorized}, fmt.Errorf(
			"renderhour needs an API key (rh_...) or a signed-in RenderHour account")
	}
	base := strings.TrimRight(secretField(secret, "baseUrl", "base_url"), "/")
	if base == "" {
		base = renderhourBase
	}
	if strings.TrimSpace(prompt) == "" {
		return MediaResult{Status: http.StatusBadRequest}, fmt.Errorf("prompt is required")
	}
	request := map[string]any{"model": model, "prompt": prompt}
	if kind == "video" {
		if ratio := renderhourAspectRatio(size, renderhourVideoRatios); ratio != "" {
			request["aspect_ratio"] = ratio
		}
	} else {
		count := n
		if count < 1 {
			count = 1
		}
		if count > 4 {
			count = 4
		}
		request["count"] = count
		if ratio := renderhourAspectRatio(size, renderhourImageRatios); ratio != "" {
			request["aspect_ratio"] = ratio
		}
	}
	if strings.TrimSpace(image) != "" {
		assetID, err := renderhourUpload(ctx, base, token, image)
		if err != nil {
			return MediaResult{Status: http.StatusBadGateway}, err
		}
		request["inputs"] = map[string]any{"references": []string{assetID}}
	}
	job, err := renderhourRunJob(ctx, base, token, request)
	if err != nil {
		return MediaResult{Status: renderhourErrorStatus(err)}, err
	}
	var urls []string
	for _, output := range job.Outputs {
		if output.URL != "" {
			urls = append(urls, output.URL)
		}
	}
	if len(urls) == 0 {
		return MediaResult{Status: http.StatusBadGateway}, fmt.Errorf("renderhour job %s finished without files", job.ID)
	}
	return MediaResult{Status: http.StatusOK, Payload: mediaPayload(urls)}, nil
}

type renderhourError struct {
	status  int
	message string
}

func (e *renderhourError) Error() string { return e.message }

func renderhourErrorStatus(err error) int {
	if typed, ok := err.(*renderhourError); ok && typed.status >= 400 {
		return typed.status
	}
	return http.StatusBadGateway
}

func renderhourHeaders(token string) http.Header {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	header.Set("Accept", "application/json")
	return header
}

func renderhourReadError(resp *http.Response) error {
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var doc struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(payload, &doc) == nil && doc.Error.Message != "" {
		return &renderhourError{status: resp.StatusCode,
			message: fmt.Sprintf("renderhour %s: %s", doc.Error.Code, doc.Error.Message)}
	}
	return &renderhourError{status: resp.StatusCode,
		message: fmt.Sprintf("renderhour %d: %s", resp.StatusCode, clip(payload))}
}

// decodeReferenceImage accepts a data URI or bare base64. Remote URLs are
// refused here so the router never fetches caller-chosen hosts.
func decodeReferenceImage(image string) ([]byte, string, error) {
	trimmed := strings.TrimSpace(image)
	contentType := "image/png"
	if strings.HasPrefix(trimmed, "data:") {
		comma := strings.Index(trimmed, ",")
		if comma < 0 {
			return nil, "", fmt.Errorf("reference image data URI is malformed")
		}
		meta := trimmed[5:comma]
		if semi := strings.Index(meta, ";"); semi >= 0 {
			contentType = meta[:semi]
		} else if meta != "" {
			contentType = meta
		}
		trimmed = trimmed[comma+1:]
	} else if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
		return nil, "", fmt.Errorf("reference image must be a data URI or base64, not a URL")
	}
	raw, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		raw, err = base64.RawStdEncoding.DecodeString(trimmed)
		if err != nil {
			return nil, "", fmt.Errorf("reference image is not valid base64")
		}
	}
	switch contentType {
	case "image/png", "image/jpeg", "image/webp":
	default:
		contentType = sniffImageType(raw)
	}
	return raw, contentType, nil
}

func sniffImageType(raw []byte) string {
	if len(raw) >= 2 && raw[0] == 0xff && raw[1] == 0xd8 {
		return "image/jpeg"
	}
	if len(raw) >= 12 && string(raw[:4]) == "RIFF" && string(raw[8:12]) == "WEBP" {
		return "image/webp"
	}
	return "image/png"
}

func renderhourUpload(ctx context.Context, base, token, image string) (string, error) {
	raw, contentType, err := decodeReferenceImage(image)
	if err != nil {
		return "", err
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	partHeader := textproto.MIMEHeader{}
	partHeader.Set("Content-Disposition", `form-data; name="file"; filename="input"`)
	partHeader.Set("Content-Type", contentType)
	part, err := writer.CreatePart(partHeader)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(raw); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/uploads", &body)
	if err != nil {
		return "", err
	}
	req.Header = renderhourHeaders(token)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	resp, err := httpClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return "", renderhourReadError(resp)
	}
	var doc struct {
		ID string `json:"id"`
	}
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if json.Unmarshal(payload, &doc) != nil || doc.ID == "" {
		return "", fmt.Errorf("renderhour upload answered without an id")
	}
	return doc.ID, nil
}

func renderhourRunJob(ctx context.Context, base, token string, request map[string]any) (*renderhourJob, error) {
	wire, _ := json.Marshal(request)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/generations", bytes.NewReader(wire))
	if err != nil {
		return nil, err
	}
	req.Header = renderhourHeaders(token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", newUUID())
	resp, err := httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, renderhourReadError(resp)
	}
	var job renderhourJob
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if json.Unmarshal(payload, &job) != nil || job.ID == "" {
		return nil, fmt.Errorf("renderhour answered without a job id")
	}

	pollInterval := envDuration("RENDERHOUR_POLL_MS", 2*time.Second)
	deadline := time.Now().Add(envDuration("RENDERHOUR_TIMEOUT_MS", 300*time.Second))
	retries := 0
	for {
		if settled, err := renderhourSettled(&job); settled {
			return &job, err
		}
		if time.Now().Add(pollInterval).After(deadline) {
			return nil, &renderhourError{status: http.StatusGatewayTimeout,
				message: fmt.Sprintf("renderhour job %s did not finish in time", job.ID)}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pollInterval):
		}
		pollReq, err := http.NewRequestWithContext(ctx, http.MethodGet,
			base+"/v1/generations/"+url.PathEscape(job.ID), nil)
		if err != nil {
			return nil, err
		}
		pollReq.Header = renderhourHeaders(token)
		pollResp, err := httpClient().Do(pollReq)
		if err != nil {
			return nil, err
		}
		if pollResp.StatusCode >= 400 {
			retryable := pollResp.StatusCode == 429 || pollResp.StatusCode >= 500
			readErr := renderhourReadError(pollResp)
			pollResp.Body.Close()
			if retryable && retries < 5 {
				retries++
				continue
			}
			return nil, readErr
		}
		retries = 0
		payload, _ := io.ReadAll(io.LimitReader(pollResp.Body, 1<<20))
		pollResp.Body.Close()
		if json.Unmarshal(payload, &job) != nil {
			return nil, fmt.Errorf("renderhour job poll returned invalid JSON")
		}
	}
}

func renderhourSettled(job *renderhourJob) (bool, error) {
	switch job.Status {
	case "failed":
		status := http.StatusBadGateway
		switch job.FailureReason {
		case "moderation", "invalid_input":
			status = http.StatusUnprocessableEntity
		case "timeout", "expired":
			status = http.StatusGatewayTimeout
		}
		reason := job.FailureReason
		if reason == "" {
			reason = "unknown reason"
		}
		return true, &renderhourError{status: status,
			message: fmt.Sprintf("renderhour job %s failed: %s", job.ID, reason)}
	case "succeeded":
		if len(job.Outputs) == 0 {
			return true, &renderhourError{status: http.StatusBadGateway,
				message: fmt.Sprintf("renderhour job %s finished without files", job.ID)}
		}
		return true, nil
	}
	return false, nil
}

// --- Adobe Firefly ---

const (
	fireflySubmitURL = "https://firefly-3p.ff.adobe.io/v2/3p-images/generate-async"
	fireflyUploadURL = "https://firefly-3p.ff.adobe.io/v2/storage/image"
	fireflyIMSURL    = "https://adobeid-na1.services.adobe.com/ims/check/v6/token?jslVersion=v2-v0.48.0-1-g1e322cb"
	fireflyScope     = "AdobeID,firefly_api,openid,pps.read,pps.write,additional_info.projectedProductContext," +
		"additional_info.ownerOrg,uds_read,uds_write,ab.manage,read_organizations," +
		"additional_info.roles,account_cluster.read,creative_production,tk_platform," +
		"tk_platform_sync,profile"
	fireflyUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"
)

type fireflySpec struct {
	upstreamID, upstreamVersion, family string
}

var fireflySpecs = map[string]fireflySpec{
	"nano-banana-pro":   {"gemini-flash", "nano-banana-2", "nano"},
	"nano-banana":       {"gemini-flash", "nano-banana", "nano"},
	"nano-banana-2":     {"gemini-flash", "nano-banana-3", "nano"},
	"gpt-image":         {"gpt-image", "2", "gpt-image"},
	"gpt-image-2":       {"gpt-image", "2", "gpt-image"},
	"gpt-image-1.5":     {"gpt-image", "1.5", "gpt-image"},
	"flux-2":            {"flux", "2", "generic"},
	"flux-pro":          {"flux", "fluxPro", "generic"},
	"flux-ultra":        {"flux", "fluxUltra", "generic"},
	"seedream-4":        {"seedream", "seedream_v4", "generic"},
	"seedream-5-lite":   {"seedream", "seedream_v5_lite", "generic"},
	"runway-gen4-image": {"runway-gen4-image", "gen4_image", "generic"},
}

func resolveFireflyModel(model string) (string, fireflySpec) {
	raw := strings.ToLower(strings.TrimSpace(model))
	raw = strings.TrimPrefix(raw, "adobe-firefly/")
	raw = strings.TrimPrefix(raw, "firefly/")
	switch {
	case strings.Contains(raw, "nano-banana-2") || strings.Contains(raw, "nano-banana2") ||
		strings.Contains(raw, "nano-banana-3"):
		return "nano-banana-2", fireflySpecs["nano-banana-2"]
	case strings.Contains(raw, "nano-banana-pro"):
		return "nano-banana-pro", fireflySpecs["nano-banana-pro"]
	case strings.Contains(raw, "nano-banana"):
		return "nano-banana", fireflySpecs["nano-banana"]
	case strings.Contains(raw, "gpt-image-1.5") || strings.Contains(raw, "gpt-image1.5"):
		return "gpt-image-1.5", fireflySpecs["gpt-image-1.5"]
	case strings.Contains(raw, "gpt-image"):
		return "gpt-image-2", fireflySpecs["gpt-image-2"]
	case strings.Contains(raw, "flux-ultra") || strings.Contains(raw, "fluxultra"):
		return "flux-ultra", fireflySpecs["flux-ultra"]
	case strings.Contains(raw, "flux-pro") || strings.Contains(raw, "fluxpro"):
		return "flux-pro", fireflySpecs["flux-pro"]
	case strings.Contains(raw, "flux"):
		return "flux-2", fireflySpecs["flux-2"]
	case strings.Contains(raw, "seedream-5") || strings.Contains(raw, "seedream_v5"):
		return "seedream-5-lite", fireflySpecs["seedream-5-lite"]
	case strings.Contains(raw, "seedream"):
		return "seedream-4", fireflySpecs["seedream-4"]
	case strings.Contains(raw, "runway"):
		return "runway-gen4-image", fireflySpecs["runway-gen4-image"]
	}
	if spec, ok := fireflySpecs[raw]; ok {
		return raw, spec
	}
	return "nano-banana-pro", fireflySpecs["nano-banana-pro"]
}

var fireflyJWTpattern = regexp.MustCompile(`eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)

// fireflyCredential pulls the IMS JWT, cookie and ARP session id out of a
// pasted credential: raw JWT, "Bearer <jwt>", a cookie header, two lines
// (JWT + cookie/arp), or JSON from sign-in.
func fireflyCredential(secret string) (token, cookie, arp string) {
	cookie = secretField(secret, "cookie", "Cookie")
	arp = secretField(secret, "arpSessionId", "arp_session_id", "x-arp-session-id")
	token = secretField(secret, "access_token", "accessToken", "token")
	raw := strings.TrimSpace(secret)
	if token == "" {
		if match := fireflyJWTpattern.FindString(raw); match != "" {
			token = match
		}
	}
	if cookie == "" && strings.Contains(raw, "=") && strings.Contains(raw, ";") {
		// Keep only cookie-looking lines; drop JWT lines.
		var parts []string
		for _, line := range strings.FieldsFunc(raw, func(r rune) bool { return r == '\n' || r == '\r' }) {
			line = strings.TrimSpace(line)
			if line == "" || fireflyJWTpattern.MatchString(line) && !strings.Contains(line, "=") {
				continue
			}
			if strings.Contains(line, "=") {
				parts = append(parts, strings.TrimSuffix(line, ";"))
			} else if arp == "" && len(line) > 20 {
				arp = line
			}
		}
		cookie = strings.Join(parts, "; ")
	}
	if arp == "" && cookie != "" {
		for _, pair := range strings.Split(cookie, ";") {
			name, value, ok := strings.Cut(strings.TrimSpace(pair), "=")
			if ok && name == "sherlockToken" {
				arp = value
			}
		}
	}
	return token, cookie, arp
}

func fireflyAPIKey() string {
	return oauthpub.Resolve("adobe_firefly_api_key", "ADOBE_FIREFLY_API_KEY")
}

// fireflyExchangeCookie mints an IMS token from Adobe session cookies.
func fireflyExchangeCookie(ctx context.Context, cookie string) (string, error) {
	form := url.Values{}
	form.Set("client_id", fireflyAPIKey())
	form.Set("scope", fireflyScope)
	form.Set("guest_allowed", "false")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fireflyIMSURL,
		strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded;charset=UTF-8")
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Origin", "https://firefly.adobe.com")
	req.Header.Set("Referer", "https://firefly.adobe.com/")
	req.Header.Set("User-Agent", fireflyUserAgent)
	resp, err := webClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var doc struct {
		AccessToken      string `json:"access_token"`
		Error            string `json:"error"`
		ErrorDescription string `json:"error_description"`
	}
	_ = json.Unmarshal(payload, &doc)
	if resp.StatusCode >= 400 || doc.AccessToken == "" {
		detail := doc.ErrorDescription
		if detail == "" {
			detail = doc.Error
		}
		if detail == "" {
			detail = clip(payload)
		}
		return "", fmt.Errorf("adobe IMS cookie exchange failed (%d): %s. "+
			"Firefly page cookies alone mint a guest token; paste the Authorization JWT from a firefly-3p.ff.adobe.io request instead",
			resp.StatusCode, detail)
	}
	return doc.AccessToken, nil
}

func fireflyHeaders(token, cookie, arp string) http.Header {
	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)
	header.Set("x-api-key", fireflyAPIKey())
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "*/*")
	header.Set("Origin", "https://firefly.adobe.com")
	header.Set("Referer", "https://firefly.adobe.com/")
	header.Set("User-Agent", fireflyUserAgent)
	if cookie != "" {
		header.Set("Cookie", cookie)
	}
	if arp != "" {
		header.Set("x-arp-session-id", arp)
	}
	return header
}

var fireflySizeMap = map[string]map[string][2]int{
	"1K": {"1:1": {1024, 1024}, "16:9": {1360, 768}, "9:16": {768, 1360}, "4:3": {1152, 864}, "3:4": {864, 1152}},
	"2K": {"1:1": {2048, 2048}, "16:9": {2752, 1536}, "9:16": {1536, 2752}, "4:3": {2048, 1536}, "3:4": {1536, 2048}},
	"4K": {"1:1": {4096, 4096}, "16:9": {5504, 3072}, "9:16": {3072, 5504}, "4:3": {4096, 3072}, "3:4": {3072, 4096}},
}

func fireflyAspectRatio(size string) string {
	raw := strings.TrimSpace(strings.ReplaceAll(size, "_", ":"))
	if raw == "" || strings.EqualFold(raw, "auto") {
		return "1:1"
	}
	if regexp.MustCompile(`^\d+:\d+$`).MatchString(raw) {
		if _, ok := fireflySizeMap["2K"][raw]; ok {
			return raw
		}
		// Normalize an arbitrary ratio to the nearest supported one.
		if ratio := renderhourAspectRatio(raw, []string{"1:1", "16:9", "9:16", "4:3", "3:4"}); ratio != "" {
			return ratio
		}
		return "1:1"
	}
	if ratio := renderhourAspectRatio(raw, []string{"1:1", "16:9", "9:16", "4:3", "3:4"}); ratio != "" {
		return ratio
	}
	return "1:1"
}

func buildFireflyPayload(prompt string, spec fireflySpec, size string, sourceIDs []string) map[string]any {
	ratio := fireflyAspectRatio(size)
	seed := time.Now().UnixMilli() % 999999
	if spec.family == "gpt-image" {
		payload := map[string]any{
			"n": 1, "seeds": []int64{seed},
			"output":               map[string]any{"storeInputs": true},
			"prompt":               prompt,
			"referenceBlobs":       []any{},
			"modelSpecificPayload": map[string]any{"size": "auto"},
			"modelId":              spec.upstreamID,
			"modelVersion":         spec.upstreamVersion,
			"generationMetadata":   map[string]any{"module": "text2image", "submodule": "ff-image-generate"},
			"generationSettings":   map[string]any{"detailLevel": 3},
		}
		if len(sourceIDs) > 0 {
			payload["generationMetadata"] = map[string]any{"module": "image2image", "submodule": "ff-image-generate"}
			payload["modelSpecificPayload"] = map[string]any{}
			var blobs []any
			for _, id := range sourceIDs {
				blobs = append(blobs, map[string]any{"id": id, "usage": "subject"})
			}
			payload["referenceBlobs"] = blobs
		}
		return payload
	}
	resolution := "2K"
	lower := strings.ToLower(size)
	if strings.Contains(lower, "4k") || strings.Contains(lower, "4096") || strings.Contains(lower, "3840") {
		resolution = "4K"
	} else if strings.Contains(lower, "1k") || strings.Contains(lower, "1024x1024") {
		resolution = "1K"
	}
	pixel := fireflySizeMap[resolution][ratio]
	payload := map[string]any{
		"modelId": spec.upstreamID, "modelVersion": spec.upstreamVersion,
		"n": 1, "prompt": prompt,
		"size":         map[string]any{"width": pixel[0], "height": pixel[1]},
		"seeds":        []int64{seed},
		"groundSearch": false, "skipCai": false,
		"output":             map[string]any{"storeInputs": true},
		"generationMetadata": map[string]any{"module": "text2image", "submodule": "ff-image-generate"},
		"modelSpecificPayload": map[string]any{
			"parameters":  map[string]any{"addWatermark": false},
			"aspectRatio": ratio,
		},
		"referenceBlobs": []any{},
	}
	if len(sourceIDs) > 0 {
		var blobs []any
		for _, id := range sourceIDs {
			blobs = append(blobs, map[string]any{"id": id, "usage": "general"})
		}
		payload["referenceBlobs"] = blobs
		if spec.family == "generic" {
			payload["generationMetadata"] = map[string]any{"module": "image2image", "submodule": "ff-image-generate"}
		}
	}
	return payload
}

func fireflyUpload(ctx context.Context, token, cookie, arp, image string) (string, error) {
	raw, contentType, err := decodeReferenceImage(image)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fireflyUploadURL, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header = fireflyHeaders(token, cookie, arp)
	req.Header.Set("Content-Type", contentType)
	resp, err := webClient().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	payload, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("adobe firefly reference upload failed (%d): %s", resp.StatusCode, clip(payload))
	}
	var doc struct {
		Images []struct {
			ID string `json:"id"`
		} `json:"images"`
		ID string `json:"id"`
	}
	_ = json.Unmarshal(payload, &doc)
	if len(doc.Images) > 0 && doc.Images[0].ID != "" {
		return doc.Images[0].ID, nil
	}
	if doc.ID != "" {
		return doc.ID, nil
	}
	return "", fmt.Errorf("adobe firefly reference upload returned no image id")
}

func fireflyImage(ctx context.Context, model, secret, prompt, size, image string) (MediaResult, error) {
	if strings.TrimSpace(prompt) == "" {
		return MediaResult{Status: http.StatusBadRequest}, fmt.Errorf("prompt is required for Adobe Firefly image generation")
	}
	token, cookie, arp := fireflyCredential(secret)
	if token == "" && cookie != "" {
		exchanged, err := fireflyExchangeCookie(ctx, cookie)
		if err != nil {
			return MediaResult{Status: http.StatusUnauthorized}, err
		}
		token = exchanged
	}
	if token == "" {
		return MediaResult{Status: http.StatusUnauthorized}, fmt.Errorf(
			"adobe-firefly needs the Authorization JWT from a firefly-3p.ff.adobe.io request on firefly.adobe.com (starts with eyJ), or Adobe session cookies")
	}
	_, spec := resolveFireflyModel(model)
	var sourceIDs []string
	if strings.TrimSpace(image) != "" {
		id, err := fireflyUpload(ctx, token, cookie, arp, image)
		if err != nil {
			return MediaResult{Status: http.StatusBadGateway}, err
		}
		sourceIDs = append(sourceIDs, id)
	}
	payload := buildFireflyPayload(prompt, spec, size, sourceIDs)
	wire, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fireflySubmitURL, bytes.NewReader(wire))
	if err != nil {
		return MediaResult{Status: http.StatusBadGateway}, err
	}
	req.Header = fireflyHeaders(token, cookie, arp)
	resp, err := webClient().Do(req)
	if err != nil {
		return MediaResult{Status: http.StatusBadGateway}, err
	}
	defer resp.Body.Close()
	submitBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == http.StatusRequestTimeout || resp.StatusCode == http.StatusTooManyRequests {
		return MediaResult{Status: resp.StatusCode}, fmt.Errorf(
			"adobe firefly submit failed (HTTP %d \"system under load\"). Paste a second line with the x-arp-session-id value or the full firefly.adobe.com Cookie from a successful generate-async request, then retry", resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		status := resp.StatusCode
		if status >= 500 {
			status = http.StatusBadGateway
		}
		return MediaResult{Status: status}, fmt.Errorf(
			"adobe firefly image submit failed (%d): %s", resp.StatusCode, clip(submitBody))
	}
	pollURL := fireflyResultLink(resp.Header, submitBody)
	if pollURL == "" {
		// Some submits answer with the finished outputs directly.
		if mediaURL := fireflyMediaURL(submitBody); mediaURL != "" {
			return MediaResult{Status: http.StatusOK, Payload: mediaPayload([]string{mediaURL})}, nil
		}
		return MediaResult{Status: http.StatusBadGateway}, fmt.Errorf(
			"adobe firefly submit succeeded but no poll URL was returned")
	}
	mediaURL, err := fireflyPoll(ctx, normalizeFireflyPollURL(pollURL), token)
	if err != nil {
		return MediaResult{Status: http.StatusBadGateway}, err
	}
	return MediaResult{Status: http.StatusOK, Payload: mediaPayload([]string{mediaURL})}, nil
}

func fireflyResultLink(header http.Header, body []byte) string {
	if override := strings.TrimSpace(header.Get("x-override-status-link")); override != "" {
		return override
	}
	var doc struct {
		Links struct {
			Result json.RawMessage `json:"result"`
		} `json:"links"`
		StatusURL string `json:"statusUrl"`
		ResultURL string `json:"resultUrl"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return ""
	}
	var resultText string
	if json.Unmarshal(doc.Links.Result, &resultText) == nil && resultText != "" {
		return resultText
	}
	var resultObj struct {
		Href string `json:"href"`
	}
	if json.Unmarshal(doc.Links.Result, &resultObj) == nil && resultObj.Href != "" {
		return resultObj.Href
	}
	if doc.StatusURL != "" {
		return doc.StatusURL
	}
	return doc.ResultURL
}

// normalizeFireflyPollURL rewrites firefly-epo job hosts to the BKS host the
// browser polls.
func normalizeFireflyPollURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return raw
	}
	host := strings.ToLower(parsed.Hostname())
	if !strings.HasPrefix(host, "firefly-epo") {
		return raw
	}
	path := parsed.Path
	if !strings.Contains(path, "/jobs/result/") && !strings.Contains(path, "/v2/status") &&
		!strings.Contains(path, "/status/") {
		return raw
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	jobID := parts[len(parts)-1]
	if jobID == "" || jobID == "status" || jobID == "result" {
		return raw
	}
	epoID := strings.Split(strings.TrimPrefix(host, "firefly-epo"), ".")[0]
	bksID := epoID
	if len(bksID) > 4 {
		bksID = bksID[:4]
	}
	return fmt.Sprintf("https://bks-epo%s.adobe.io/v2/jobs/result/%s?host=%s", bksID, jobID, host)
}

func fireflyMediaURL(body []byte) string {
	var doc struct {
		Outputs []struct {
			Image struct {
				PresignedURL string `json:"presignedUrl"`
			} `json:"image"`
		} `json:"outputs"`
	}
	if json.Unmarshal(body, &doc) == nil {
		for _, output := range doc.Outputs {
			if output.Image.PresignedURL != "" {
				return output.Image.PresignedURL
			}
		}
	}
	// Fallback: first presigned-looking image URL anywhere in the body.
	match := regexp.MustCompile(`https://[^"\\ ]+\.(?:png|jpg|jpeg|webp)(?:\?[^"\\ ]*)?`).FindString(string(body))
	return match
}

func fireflyPoll(ctx context.Context, pollURL, token string) (string, error) {
	interval := envDuration("ADOBE_FIREFLY_POLL_MS", 3*time.Second)
	deadline := time.Now().Add(envDuration("ADOBE_FIREFLY_TIMEOUT_MS", 180*time.Second))
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, pollURL, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "*/*")
		req.Header.Set("Cache-Control", "no-cache")
		req.Header.Set("User-Agent", fireflyUserAgent)
		req.Header.Set("Referer", "https://firefly.adobe.com/")
		resp, err := webClient().Do(req)
		if err != nil {
			return "", err
		}
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		status := resp.StatusCode
		accessError := resp.Header.Get("x-access-error")
		resp.Body.Close()
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			if accessError == "taste_exhausted" {
				return "", fmt.Errorf("adobe firefly quota exhausted for this account")
			}
			return "", fmt.Errorf("adobe firefly token invalid or expired; paste a fresh JWT")
		}
		if mediaURL := fireflyMediaURL(payload); mediaURL != "" {
			return mediaURL, nil
		}
		var doc struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal(payload, &doc)
		switch strings.ToUpper(doc.Status) {
		case "FAILED", "CANCELLED", "CANCELED", "ERROR":
			return "", fmt.Errorf("adobe firefly job %s: %s", doc.Status, clip(payload))
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("adobe firefly job did not finish in time")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(interval):
		}
	}
}
