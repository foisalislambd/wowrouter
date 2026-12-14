package httpapi

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"airoute/server/internal/secret"
	"airoute/server/internal/store"
)

func securityTestHandler(t *testing.T) (*store.Store, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, New(db, "", "127.0.0.1:8787", dir).Handler()
}

func securityRequest(handler http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := jsonRequest(method, path, body)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return out
}

func adminCookie(t *testing.T, db *store.Store) *http.Cookie {
	t.Helper()
	token, _, err := db.CreateSessionFor(store.LegacyUserID, store.RoleAdmin, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: sessionCookie, Value: token}
}

func totpCodeForTest(t *testing.T, secretB32 string, counter int64) string {
	t.Helper()
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secretB32)
	if err != nil {
		t.Fatal(err)
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(counter))
	mac := hmac.New(sha1.New, raw)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset])&0x7f)<<24 | uint32(sum[offset+1])<<16 |
		uint32(sum[offset+2])<<8 | uint32(sum[offset+3])
	return fmt.Sprintf("%06d", value%1_000_000)
}

func TestSecurityRequiresPanelPassword(t *testing.T) {
	db, handler := securityTestHandler(t)
	_ = db
	rec := securityRequest(handler, http.MethodPost, "/api/security/totp/enroll", `{}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("enroll without password = %d %s", rec.Code, rec.Body.String())
	}
	rec = securityRequest(handler, http.MethodPost, "/api/security/users",
		`{"username":"alice","password":"password-1","role":"viewer"}`, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("create user without password = %d %s", rec.Code, rec.Body.String())
	}
	rec = securityRequest(handler, http.MethodGet, "/api/security/status", "", nil)
	if rec.Code != http.StatusOK || decodeBody(t, rec)["passwordOn"] != false {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSecurityLoginTOTPFlow(t *testing.T) {
	db, handler := securityTestHandler(t)
	if err := db.ConfigurePanelAuth(true, "local-pass", ""); err != nil {
		t.Fatal(err)
	}
	cookie := adminCookie(t, db)
	rec := securityRequest(handler, http.MethodPost, "/api/security/totp/enroll", `{}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("enroll = %d %s", rec.Code, rec.Body.String())
	}
	secretB32 := decodeBody(t, rec)["secret"].(string)
	counter := time.Now().Unix() / 30
	code := totpCodeForTest(t, secretB32, counter)
	rec = securityRequest(handler, http.MethodPost, "/api/security/totp/confirm",
		fmt.Sprintf(`{"code":%q}`, code), cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm = %d %s", rec.Code, rec.Body.String())
	}
	// Password login no longer creates a session.
	rec = securityRequest(handler, http.MethodPost, "/api/session", `{"password":"local-pass"}`, nil)
	body := decodeBody(t, rec)
	if rec.Code != http.StatusOK || body["totpRequired"] != true || body["authenticated"] != false {
		t.Fatalf("login = %d %s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("session cookie issued before TOTP")
	}
	challenge := body["challenge"].(string)
	// Wrong code: rejected, and the one-time challenge is burned.
	rec = securityRequest(handler, http.MethodPost, "/api/session/totp",
		fmt.Sprintf(`{"challenge":%q,"code":"000000"}`, challenge), nil)
	if rec.Code != http.StatusUnauthorized && totpCodeForTest(t, secretB32, counter+1) != "000000" {
		t.Fatalf("wrong code = %d %s", rec.Code, rec.Body.String())
	}
	nextCode := totpCodeForTest(t, secretB32, counter+1)
	rec = securityRequest(handler, http.MethodPost, "/api/session/totp",
		fmt.Sprintf(`{"challenge":%q,"code":%q}`, challenge, nextCode), nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("burned challenge accepted = %d %s", rec.Code, rec.Body.String())
	}
	// Fresh login + the next-step code (inside the ±1 window, past the
	// confirm counter) completes and sets the cookie.
	rec = securityRequest(handler, http.MethodPost, "/api/session", `{"password":"local-pass"}`, nil)
	challenge = decodeBody(t, rec)["challenge"].(string)
	rec = securityRequest(handler, http.MethodPost, "/api/session/totp",
		fmt.Sprintf(`{"challenge":%q,"code":%q}`, challenge, nextCode), nil)
	if rec.Code != http.StatusOK || len(rec.Result().Cookies()) == 0 {
		t.Fatalf("totp login = %d %s", rec.Code, rec.Body.String())
	}
	// Challenge replay is rejected even with a valid code.
	rec = securityRequest(handler, http.MethodPost, "/api/session/totp",
		fmt.Sprintf(`{"challenge":%q,"code":%q}`, challenge, nextCode), nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("challenge replay = %d %s", rec.Code, rec.Body.String())
	}
}

func TestRBACViewerAndOperator(t *testing.T) {
	db, handler := securityTestHandler(t)
	if err := db.ConfigurePanelAuth(true, "local-pass", ""); err != nil {
		t.Fatal(err)
	}
	viewer, err := db.CreatePanelUser("vera", "password-1", store.RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	operator, err := db.CreatePanelUser("oliver", "password-2", store.RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	cookieFor := func(user store.PanelUser) *http.Cookie {
		token, _, err := db.CreateSessionFor(user.ID, user.Role, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return &http.Cookie{Name: sessionCookie, Value: token}
	}
	viewerCookie, operatorCookie := cookieFor(viewer), cookieFor(operator)

	if rec := securityRequest(handler, http.MethodGet, "/api/settings", "", viewerCookie); rec.Code != http.StatusOK {
		t.Fatalf("viewer GET = %d %s", rec.Code, rec.Body.String())
	}
	if rec := securityRequest(handler, http.MethodPost, "/api/keys", `{"name":"x"}`, viewerCookie); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer mutation = %d %s", rec.Code, rec.Body.String())
	}
	if rec := securityRequest(handler, http.MethodPost, "/api/security/users",
		`{"username":"mallory","password":"password-3","role":"admin"}`, operatorCookie); rec.Code != http.StatusForbidden {
		t.Fatalf("operator user management = %d %s", rec.Code, rec.Body.String())
	}
	if rec := securityRequest(handler, http.MethodPost, "/api/security/totp/enroll", `{}`, operatorCookie); rec.Code != http.StatusForbidden {
		t.Fatalf("operator security route = %d %s", rec.Code, rec.Body.String())
	}
	if rec := securityRequest(handler, http.MethodPost, "/api/backups/abc/restore", `{}`, operatorCookie); rec.Code != http.StatusForbidden {
		t.Fatalf("operator backup restore = %d %s", rec.Code, rec.Body.String())
	}
	if rec := securityRequest(handler, http.MethodDelete, "/api/backups/abc", "", operatorCookie); rec.Code != http.StatusForbidden {
		t.Fatalf("operator backup delete = %d %s", rec.Code, rec.Body.String())
	}
	// Operator can do ordinary mutations.
	if rec := securityRequest(handler, http.MethodDelete, "/api/activity", "", operatorCookie); rec.Code == http.StatusForbidden {
		t.Fatalf("operator ordinary mutation blocked = %d %s", rec.Code, rec.Body.String())
	}
	// User login with username works and carries the role.
	rec := securityRequest(handler, http.MethodPost, "/api/session",
		`{"username":"vera","password":"password-1"}`, nil)
	if rec.Code != http.StatusOK || decodeBody(t, rec)["role"] != store.RoleViewer {
		t.Fatalf("viewer login = %d %s", rec.Code, rec.Body.String())
	}
	// Status shows users to an admin.
	rec = securityRequest(handler, http.MethodGet, "/api/security/status", "", adminCookie(t, db))
	body := decodeBody(t, rec)
	if rec.Code != http.StatusOK || body["passwordOn"] != true || body["role"] != store.RoleAdmin {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	if users, ok := body["users"].([]any); !ok || len(users) != 2 {
		t.Fatalf("status users = %v", body["users"])
	}
}

// --- passkey fixtures --------------------------------------------------------
// A real authenticator is not available in CI, so these build the same
// attestation/assertion bytes a browser would deliver, signed by a
// generated P-256 key.

func cborTestHead(major byte, arg uint64) []byte {
	switch {
	case arg < 24:
		return []byte{major<<5 | byte(arg)}
	case arg < 256:
		return []byte{major<<5 | 24, byte(arg)}
	case arg < 65536:
		return []byte{major<<5 | 25, byte(arg >> 8), byte(arg)}
	default:
		out := []byte{major<<5 | 26, 0, 0, 0, 0}
		binary.BigEndian.PutUint32(out[1:], uint32(arg))
		return out
	}
}

func cborTestInt(value int64) []byte {
	if value >= 0 {
		return cborTestHead(0, uint64(value))
	}
	return cborTestHead(1, uint64(-1-value))
}

func cborTestBytes(value []byte) []byte {
	return append(cborTestHead(2, uint64(len(value))), value...)
}

func cborTestText(value string) []byte {
	return append(cborTestHead(3, uint64(len(value))), value...)
}

func pad32(value *big.Int) []byte {
	raw := value.Bytes()
	out := make([]byte, 32)
	copy(out[32-len(raw):], raw)
	return out
}

func clientDataJSON(ceremony, challenge string) []byte {
	return []byte(fmt.Sprintf(`{"type":%q,"challenge":%q,"origin":"http://127.0.0.1:8787","crossOrigin":false}`,
		ceremony, challenge))
}

func TestPasskeyRegisterAndLogin(t *testing.T) {
	db, handler := securityTestHandler(t)
	if err := db.ConfigurePanelAuth(true, "local-pass", ""); err != nil {
		t.Fatal(err)
	}
	cookie := adminCookie(t, db)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	credentialID := []byte("test-credential-id-0123456789")

	rec := securityRequest(handler, http.MethodPost, "/api/security/passkeys/options", `{"name":"Test key"}`, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("register options = %d %s", rec.Code, rec.Body.String())
	}
	options := decodeBody(t, rec)
	challenge, token := options["challenge"].(string), options["token"].(string)

	rpHash := sha256.Sum256([]byte("127.0.0.1"))
	cose := bytes.Join([][]byte{
		cborTestHead(5, 5),
		cborTestInt(1), cborTestInt(2),
		cborTestInt(3), cborTestInt(-7),
		cborTestInt(-1), cborTestInt(1),
		cborTestInt(-2), cborTestBytes(pad32(key.X)),
		cborTestInt(-3), cborTestBytes(pad32(key.Y)),
	}, nil)
	authData := bytes.Join([][]byte{
		rpHash[:], {0x45}, {0, 0, 0, 0}, make([]byte, 16),
		{byte(len(credentialID) >> 8), byte(len(credentialID))}, credentialID, cose,
	}, nil)
	attestation := bytes.Join([][]byte{
		cborTestHead(5, 3),
		cborTestText("fmt"), cborTestText("none"),
		cborTestText("attStmt"), cborTestHead(5, 0),
		cborTestText("authData"), cborTestBytes(authData),
	}, nil)
	credential := map[string]any{
		"id": base64.RawURLEncoding.EncodeToString(credentialID), "rawId": base64.RawURLEncoding.EncodeToString(credentialID),
		"type": "public-key",
		"response": map[string]any{
			"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientDataJSON("webauthn.create", challenge)),
			"attestationObject": base64.RawURLEncoding.EncodeToString(attestation),
		},
	}
	payload, _ := json.Marshal(map[string]any{"token": token, "name": "Test key", "credential": credential})
	rec = securityRequest(handler, http.MethodPost, "/api/security/passkeys/verify", string(payload), cookie)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register verify = %d %s", rec.Code, rec.Body.String())
	}
	// Registration challenge cannot be replayed.
	rec = securityRequest(handler, http.MethodPost, "/api/security/passkeys/verify", string(payload), cookie)
	if rec.Code == http.StatusCreated {
		t.Fatal("registration challenge replayed")
	}
	rec = securityRequest(handler, http.MethodGet, "/api/security/status", "", cookie)
	if passkeys, ok := decodeBody(t, rec)["passkeys"].([]any); !ok || len(passkeys) != 1 {
		t.Fatalf("status passkeys = %s", rec.Body.String())
	}

	assert := func(signCount uint32) *httptest.ResponseRecorder {
		rec := securityRequest(handler, http.MethodPost, "/api/session/passkey/options", `{}`, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("login options = %d %s", rec.Code, rec.Body.String())
		}
		options := decodeBody(t, rec)
		challenge, token := options["challenge"].(string), options["token"].(string)
		authData := bytes.Join([][]byte{rpHash[:], {0x05},
			{byte(signCount >> 24), byte(signCount >> 16), byte(signCount >> 8), byte(signCount)}}, nil)
		clientData := clientDataJSON("webauthn.get", challenge)
		clientHash := sha256.Sum256(clientData)
		digest := sha256.Sum256(append(append([]byte{}, authData...), clientHash[:]...))
		signature, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		payload, _ := json.Marshal(map[string]any{
			"token": token,
			"credential": map[string]any{
				"id": base64.RawURLEncoding.EncodeToString(credentialID), "rawId": base64.RawURLEncoding.EncodeToString(credentialID),
				"type": "public-key",
				"response": map[string]any{
					"clientDataJSON":    base64.RawURLEncoding.EncodeToString(clientData),
					"authenticatorData": base64.RawURLEncoding.EncodeToString(authData),
					"signature":         base64.RawURLEncoding.EncodeToString(signature),
				},
			},
		})
		return securityRequest(handler, http.MethodPost, "/api/session/passkey/verify", string(payload), nil)
	}

	rec = assert(5)
	if rec.Code != http.StatusOK || len(rec.Result().Cookies()) == 0 {
		t.Fatalf("passkey login = %d %s", rec.Code, rec.Body.String())
	}
	// Sign-counter regression (cloned authenticator signal) is rejected.
	if rec := assert(5); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sign count regression = %d %s", rec.Code, rec.Body.String())
	}
	if rec := assert(6); rec.Code != http.StatusOK {
		t.Fatalf("passkey login after regression attempt = %d %s", rec.Code, rec.Body.String())
	}
}
