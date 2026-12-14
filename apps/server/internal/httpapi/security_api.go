package httpapi

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"airoute/server/internal/store"
)

// Panel security API: TOTP two-factor, WebAuthn passkeys and RBAC users.
//
// Honest limits: passkeys are ES256 (P-256) with attestation "none" only —
// no RS256/EdDSA, no attestation statement verification, no MDS. WebAuthn
// needs a secure context; http://localhost and http://127.0.0.1 count as
// secure in browsers, other plain-http hosts do not. A real authenticator
// is not exercised in CI; tests construct attestation/assertion fixtures
// with a generated P-256 key. Everything is off by default and enabling
// any of it requires the panel password to be on plus an admin session,
// per the v1.9 safety model. Challenges are server-issued one-time tokens
// (only their hash is stored) with a 5-minute expiry.

func (s *Server) securityRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/security/status", s.securityStatus)
	mux.HandleFunc("POST /api/security/users", s.createPanelUser)
	mux.HandleFunc("PUT /api/security/users/{id}", s.updatePanelUser)
	mux.HandleFunc("DELETE /api/security/users/{id}", s.deletePanelUser)
	mux.HandleFunc("POST /api/security/totp/enroll", s.totpEnroll)
	mux.HandleFunc("POST /api/security/totp/confirm", s.totpConfirm)
	mux.HandleFunc("POST /api/security/totp/disable", s.totpDisable)
	mux.HandleFunc("POST /api/security/passkeys/options", s.passkeyRegisterOptions)
	mux.HandleFunc("POST /api/security/passkeys/verify", s.passkeyRegisterVerify)
	mux.HandleFunc("DELETE /api/security/passkeys/{id}", s.passkeyDelete)
	mux.HandleFunc("POST /api/session/totp", s.loginTOTP)
	mux.HandleFunc("POST /api/session/passkey/options", s.passkeyLoginOptions)
	mux.HandleFunc("POST /api/session/passkey/verify", s.passkeyLoginVerify)
}

// currentIdentity resolves the session cookie. ok is false with no session.
func (s *Server) currentIdentity(r *http.Request) (userID, role string, ok bool, err error) {
	if s.Store == nil {
		return "", store.RoleAdmin, false, nil
	}
	cookie, cerr := r.Cookie(sessionCookie)
	if cerr != nil {
		return "", "", false, nil
	}
	return s.Store.SessionInfo(cookie.Value)
}

// requireSecurityAdmin gates every security mutation: panel password must
// be on (400 otherwise, so the panel can explain) and the session must be
// admin. allowPanel's RBAC already blocks viewer/operator mutations under
// /api/security/; this is the second lock and covers the password-off case
// where allowPanel lets everything through.
func (s *Server) requireSecurityAdmin(w http.ResponseWriter, r *http.Request) (userID string, ok bool) {
	on, err := s.panelOn()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return "", false
	}
	if !on {
		writeAPIError(w, http.StatusBadRequest, "Set a panel password before enabling TOTP, passkeys, or user accounts.")
		return "", false
	}
	userID, role, hasSession, err := s.currentIdentity(r)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return "", false
	}
	if !hasSession {
		writeAPIError(w, http.StatusUnauthorized, signInMessage)
		return "", false
	}
	if role != store.RoleAdmin {
		writeAPIError(w, http.StatusForbidden, "Only an admin can change security settings.")
		return "", false
	}
	return userID, true
}

func (s *Server) securityStatus(w http.ResponseWriter, r *http.Request) {
	if s.Store == nil {
		writeAPIError(w, http.StatusInternalServerError, "store is not available")
		return
	}
	passwordOn, err := s.panelOn()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	userID, role, hasSession, err := s.currentIdentity(r)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !hasSession {
		// Password off (allowPanel let us in): report the off state as the
		// would-be admin so the panel can show "set a password first".
		userID, role = store.LegacyUserID, store.RoleAdmin
	}
	totpEnabled, err := s.Store.TOTPEnabled(userID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	passkeys, err := s.Store.ListPasskeys(userID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	users := []store.PanelUser{}
	if role == store.RoleAdmin {
		users, err = s.Store.ListPanelUsers()
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"passwordOn":  passwordOn,
		"totpEnabled": totpEnabled,
		"passkeys":    passkeys,
		"users":       users,
		"role":        role,
		"userId":      userID,
	})
}

// --- users -----------------------------------------------------------------

func (s *Server) createPanelUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireSecurityAdmin(w, r); !ok {
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	user, err := s.Store.CreatePanelUser(body.Username, body.Password, body.Role)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, user)
}

func (s *Server) updatePanelUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireSecurityAdmin(w, r); !ok {
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	user, err := s.Store.UpdatePanelUser(r.PathValue("id"), body.Username, body.Role, body.Password)
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func (s *Server) deletePanelUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireSecurityAdmin(w, r); !ok {
		return
	}
	err := s.Store.DeletePanelUser(r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- TOTP ------------------------------------------------------------------

// totpTarget picks whose TOTP is being managed: the caller's own identity
// by default, or another user when an admin passes userId.
func totpTarget(caller, requested string) string {
	if strings.TrimSpace(requested) != "" {
		return strings.TrimSpace(requested)
	}
	return caller
}

func (s *Server) totpEnroll(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireSecurityAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		UserID string `json:"userId"`
	}
	_ = readJSON(r, &body) // body optional
	secretB32, otpauth, err := s.Store.EnrollTOTP(totpTarget(caller, body.UserID))
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// The secret is shown exactly once, here.
	writeJSON(w, http.StatusOK, map[string]any{"secret": secretB32, "otpauthUrl": otpauth})
}

func (s *Server) totpConfirm(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireSecurityAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		UserID string `json:"userId"`
		Code   string `json:"code"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if err := s.Store.ConfirmTOTP(totpTarget(caller, body.UserID), body.Code); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"totpEnabled": true})
}

func (s *Server) totpDisable(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireSecurityAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		UserID   string `json:"userId"`
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	err := s.Store.DisableTOTP(totpTarget(caller, body.UserID), body.Password, body.Code)
	if errors.Is(err, store.ErrPanelPassword) {
		writeAPIError(w, http.StatusUnauthorized, "Incorrect password.")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"totpEnabled": false})
}

// loginTOTP completes a password login that returned totpRequired.
func (s *Server) loginTOTP(w http.ResponseWriter, r *http.Request) {
	if on, err := s.panelOn(); err != nil || !on {
		writeAPIError(w, http.StatusBadRequest, "Password protection is off.")
		return
	}
	if !s.allowLogin(clientIP(r)) {
		writeAPIError(w, http.StatusTooManyRequests, "Too many sign-in attempts. Wait a few minutes and try again.")
		return
	}
	var body struct {
		Challenge string `json:"challenge"`
		Code      string `json:"code"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	userID, _, err := s.Store.ConsumeChallenge(body.Challenge, "totp-login")
	if err != nil {
		s.noteLoginFailure(clientIP(r))
		writeAPIError(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err := s.Store.VerifyTOTP(userID, body.Code); err != nil {
		s.noteLoginFailure(clientIP(r))
		writeAPIError(w, http.StatusUnauthorized, err.Error())
		return
	}
	s.finishLogin(w, r, userID)
}

// finishLogin creates the session for an authenticated identity.
func (s *Server) finishLogin(w http.ResponseWriter, r *http.Request, userID string) {
	role, err := s.Store.IdentityRole(userID)
	if err != nil {
		writeAPIError(w, http.StatusUnauthorized, "Incorrect password.")
		return
	}
	token, expires, err := s.Store.CreateSessionFor(userID, role, sessionTTL)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	setSessionCookie(w, r, token, expires)
	writeJSON(w, http.StatusOK, map[string]any{
		"authRequired": true, "authenticated": true, "role": role, "userId": userID,
	})
}

// --- WebAuthn passkeys -------------------------------------------------------

func b64url(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

func unb64url(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	if raw, err := base64.RawURLEncoding.DecodeString(value); err == nil {
		return raw, nil
	}
	return base64.URLEncoding.DecodeString(value)
}

// rpID is the request host without the port. Browsers bind the credential
// to exactly this, so registration and login must use the same host name
// (localhost vs 127.0.0.1 are different passkeys).
func rpID(r *http.Request) string {
	host := requestHost(r)
	if parsed, _, err := net.SplitHostPort(host); err == nil {
		host = parsed
	}
	return strings.Trim(host, "[]")
}

func newWebAuthnChallenge(s *Server, kind, userID string) (challenge []byte, token string, err error) {
	challenge = make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		return nil, "", err
	}
	token, err = s.Store.CreateChallenge(kind, userID, b64url(challenge), 5*time.Minute)
	return challenge, token, err
}

func (s *Server) passkeyRegisterOptions(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireSecurityAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	_ = readJSON(r, &body)
	challenge, token, err := newWebAuthnChallenge(s, "passkey-register", caller)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	name, err := s.Store.IdentityName(caller)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	existing, err := s.Store.ListPasskeys(caller)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	exclude := []map[string]any{}
	for _, p := range existing {
		exclude = append(exclude, map[string]any{"id": p.CredentialID, "type": "public-key"})
	}
	userHandle := caller
	if userHandle == "" {
		userHandle = "legacy-admin"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token":     token,
		"challenge": b64url(challenge),
		"rp":        map[string]any{"id": rpID(r), "name": "WowRouter"},
		"user": map[string]any{
			"id": b64url([]byte(userHandle)), "name": name, "displayName": name,
		},
		"pubKeyCredParams": []map[string]any{{"type": "public-key", "alg": -7}},
		"timeout":          300000,
		"attestation":      "none",
		"authenticatorSelection": map[string]any{
			"residentKey": "preferred", "userVerification": "required",
		},
		"excludeCredentials": exclude,
	})
}

type passkeyCredentialJSON struct {
	ID       string `json:"id"`
	RawID    string `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    string `json:"clientDataJSON"`
		AttestationObject string `json:"attestationObject"`
		AuthenticatorData string `json:"authenticatorData"`
		Signature         string `json:"signature"`
		UserHandle        string `json:"userHandle"`
	} `json:"response"`
}

// checkClientData verifies type, challenge and a loopback origin whose
// host matches the rpId, and returns the raw clientDataJSON.
func checkClientData(r *http.Request, encoded, wantType, wantChallengeB64 string) ([]byte, error) {
	raw, err := unb64url(encoded)
	if err != nil {
		return nil, errors.New("invalid clientDataJSON")
	}
	var data struct {
		Type      string `json:"type"`
		Challenge string `json:"challenge"`
		Origin    string `json:"origin"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, errors.New("invalid clientDataJSON")
	}
	if data.Type != wantType {
		return nil, errors.New("unexpected WebAuthn ceremony type")
	}
	gotChallenge, err := unb64url(data.Challenge)
	if err != nil {
		return nil, errors.New("invalid WebAuthn challenge")
	}
	wantChallenge, err := unb64url(wantChallengeB64)
	if err != nil || string(gotChallenge) != string(wantChallenge) {
		return nil, errors.New("WebAuthn challenge does not match")
	}
	origin, err := url.Parse(data.Origin)
	if err != nil || !loopbackHost(origin.Host) {
		return nil, errors.New("passkeys are only accepted from a localhost origin")
	}
	originHost := origin.Hostname()
	if !strings.EqualFold(originHost, rpID(r)) {
		return nil, errors.New("passkey origin does not match this host; open the panel with the same host name you registered on")
	}
	return raw, nil
}

// parseAuthData splits authenticator data and checks the rpId hash and the
// user-present + user-verified flags (UV is required, not preferred). It returns flags, sign count and the attested
// credential data tail (when the AT flag is set).
func parseAuthData(r *http.Request, authData []byte) (flags byte, signCount uint32, attested []byte, err error) {
	if len(authData) < 37 {
		return 0, 0, nil, errors.New("authenticator data is too short")
	}
	wantHash := sha256.Sum256([]byte(rpID(r)))
	if string(authData[:32]) != string(wantHash[:]) {
		return 0, 0, nil, errors.New("passkey was registered for a different host")
	}
	flags = authData[32]
	if flags&0x01 == 0 {
		return 0, 0, nil, errors.New("authenticator did not confirm user presence")
	}
	if flags&0x04 == 0 {
		return 0, 0, nil, errors.New("authenticator did not verify the user (PIN or biometric required)")
	}
	signCount = binary.BigEndian.Uint32(authData[33:37])
	if flags&0x40 != 0 {
		attested = authData[37:]
	}
	return flags, signCount, attested, nil
}

func (s *Server) passkeyRegisterVerify(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireSecurityAdmin(w, r)
	if !ok {
		return
	}
	var body struct {
		Token      string                `json:"token"`
		Name       string                `json:"name"`
		Credential passkeyCredentialJSON `json:"credential"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	owner, challengeB64, err := s.Store.ConsumeChallenge(body.Token, "passkey-register")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if owner != caller {
		writeAPIError(w, http.StatusBadRequest, "passkey challenge belongs to another session")
		return
	}
	if _, err := checkClientData(r, body.Credential.Response.ClientDataJSON, "webauthn.create", challengeB64); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	attestationRaw, err := unb64url(body.Credential.Response.AttestationObject)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid attestation object")
		return
	}
	decoded, _, err := decodeCBOR(attestationRaw)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid attestation object")
		return
	}
	attestation, ok := decoded.(map[any]any)
	if !ok {
		writeAPIError(w, http.StatusBadRequest, "invalid attestation object")
		return
	}
	if format, _ := attestation["fmt"].(string); format != "none" {
		writeAPIError(w, http.StatusBadRequest, "only attestation \"none\" passkeys are supported")
		return
	}
	authData, _ := attestation["authData"].([]byte)
	_, signCount, attested, err := parseAuthData(r, authData)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Attested credential data: AAGUID(16) | credentialIdLength(2) |
	// credentialId | COSE public key (CBOR).
	if len(attested) < 18 {
		writeAPIError(w, http.StatusBadRequest, "attestation has no credential data")
		return
	}
	credLen := int(binary.BigEndian.Uint16(attested[16:18]))
	if len(attested) < 18+credLen {
		writeAPIError(w, http.StatusBadRequest, "attestation credential id is truncated")
		return
	}
	credentialID := attested[18 : 18+credLen]
	if rawID, err := unb64url(body.Credential.RawID); err == nil && len(rawID) > 0 &&
		string(rawID) != string(credentialID) {
		writeAPIError(w, http.StatusBadRequest, "credential id does not match attestation")
		return
	}
	coseRaw := attested[18+credLen:]
	x, y, err := parseCOSEKey(coseRaw)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	passkey, err := s.Store.CreatePasskey(caller, credentialID, x, y, signCount, body.Name)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, passkey)
}

// parseCOSEKey extracts an EC2 P-256 (ES256) public key from a COSE_Key.
func parseCOSEKey(raw []byte) (x, y []byte, err error) {
	decoded, _, err := decodeCBOR(raw)
	if err != nil {
		return nil, nil, errors.New("invalid COSE public key")
	}
	key, ok := decoded.(map[any]any)
	if !ok {
		return nil, nil, errors.New("invalid COSE public key")
	}
	if kty, _ := key[int64(1)].(int64); kty != 2 {
		return nil, nil, errors.New("only EC2 passkeys are supported")
	}
	if alg, _ := key[int64(3)].(int64); alg != -7 {
		return nil, nil, errors.New("only ES256 passkeys are supported")
	}
	if crv, _ := key[int64(-1)].(int64); crv != 1 {
		return nil, nil, errors.New("only P-256 passkeys are supported")
	}
	x, _ = key[int64(-2)].([]byte)
	y, _ = key[int64(-3)].([]byte)
	if len(x) != 32 || len(y) != 32 {
		return nil, nil, errors.New("invalid P-256 public key")
	}
	if !elliptic.P256().IsOnCurve(new(big.Int).SetBytes(x), new(big.Int).SetBytes(y)) {
		return nil, nil, errors.New("P-256 public key is not on the curve")
	}
	return x, y, nil
}

func (s *Server) passkeyDelete(w http.ResponseWriter, r *http.Request) {
	caller, ok := s.requireSecurityAdmin(w, r)
	if !ok {
		return
	}
	err := s.Store.DeletePasskey(caller, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "passkey not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) passkeyLoginOptions(w http.ResponseWriter, r *http.Request) {
	on, err := s.panelOn()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !on {
		writeAPIError(w, http.StatusBadRequest, "Password protection is off.")
		return
	}
	var body struct {
		Username string `json:"username"`
	}
	_ = readJSON(r, &body)
	// Resolve an optional username to an identity so the browser can offer
	// that account's credentials; empty means discoverable credentials.
	userID := ""
	allow := []map[string]any{}
	if strings.TrimSpace(body.Username) != "" {
		users, err := s.Store.ListPanelUsers()
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, err.Error())
			return
		}
		found := false
		for _, u := range users {
			if strings.EqualFold(u.Username, strings.TrimSpace(body.Username)) {
				userID, found = u.ID, true
			}
		}
		if !found {
			if strings.EqualFold(strings.TrimSpace(body.Username), "admin") {
				userID = store.LegacyUserID
			} else {
				// Still issue a challenge with no credentials so the
				// response does not reveal whether the user exists.
				userID = "\x00unknown"
			}
		}
		passkeys, err := s.Store.ListPasskeys(userID)
		if err != nil {
			writeAPIError(w, http.StatusInternalServerError, err.Error())
			return
		}
		for _, p := range passkeys {
			allow = append(allow, map[string]any{"id": p.CredentialID, "type": "public-key"})
		}
	}
	challenge, token, err := newWebAuthnChallenge(s, "passkey-login", userID)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"token":            token,
		"challenge":        b64url(challenge),
		"rpId":             rpID(r),
		"timeout":          300000,
		"userVerification": "required",
		"allowCredentials": allow,
	})
}

func (s *Server) passkeyLoginVerify(w http.ResponseWriter, r *http.Request) {
	if on, err := s.panelOn(); err != nil || !on {
		writeAPIError(w, http.StatusBadRequest, "Password protection is off.")
		return
	}
	if !s.allowLogin(clientIP(r)) {
		writeAPIError(w, http.StatusTooManyRequests, "Too many sign-in attempts. Wait a few minutes and try again.")
		return
	}
	var body struct {
		Token      string                `json:"token"`
		Credential passkeyCredentialJSON `json:"credential"`
	}
	if err := readJSON(r, &body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	fail := func(message string) {
		s.noteLoginFailure(clientIP(r))
		writeAPIError(w, http.StatusUnauthorized, message)
	}
	wantUser, challengeB64, err := s.Store.ConsumeChallenge(body.Token, "passkey-login")
	if err != nil {
		fail(err.Error())
		return
	}
	clientData, err := checkClientData(r, body.Credential.Response.ClientDataJSON, "webauthn.get", challengeB64)
	if err != nil {
		fail(err.Error())
		return
	}
	authData, err := unb64url(body.Credential.Response.AuthenticatorData)
	if err != nil {
		fail("invalid authenticator data")
		return
	}
	_, signCount, _, err := parseAuthData(r, authData)
	if err != nil {
		fail(err.Error())
		return
	}
	credentialID, err := unb64url(body.Credential.RawID)
	if err != nil || len(credentialID) == 0 {
		credentialID, err = unb64url(body.Credential.ID)
		if err != nil {
			fail("invalid credential id")
			return
		}
	}
	passkey, err := s.Store.PasskeyByCredentialID(credentialID)
	if err != nil {
		fail("that passkey is not registered")
		return
	}
	if wantUser != "" && wantUser != passkey.UserID {
		fail("that passkey belongs to another account")
		return
	}
	signature, err := unb64url(body.Credential.Response.Signature)
	if err != nil {
		fail("invalid passkey signature")
		return
	}
	clientHash := sha256.Sum256(clientData)
	signed := append(append([]byte{}, authData...), clientHash[:]...)
	publicKey := &ecdsa.PublicKey{
		Curve: elliptic.P256(),
		X:     new(big.Int).SetBytes(passkey.X),
		Y:     new(big.Int).SetBytes(passkey.Y),
	}
	digest := sha256.Sum256(signed)
	if !ecdsa.VerifyASN1(publicKey, digest[:], signature) {
		fail("passkey signature did not verify")
		return
	}
	if err := s.Store.UpdatePasskeySignCount(passkey.ID, signCount); err != nil {
		fail(err.Error())
		return
	}
	s.finishLogin(w, r, passkey.UserID)
}

// --- minimal CBOR decoder ----------------------------------------------------
//
// Only what WebAuthn attestation needs: unsigned/negative ints, byte and
// text strings, arrays, maps, and simple values (false/true/null, floats
// skipped as float64). Indefinite lengths are supported. Map keys are
// int64 or string in practice (COSE uses int keys, attestation text keys).

func decodeCBOR(data []byte) (any, int, error) {
	value, rest, err := cborValue(data, 0)
	if err != nil {
		return nil, 0, err
	}
	return value, len(data) - len(rest), nil
}

func cborHead(data []byte) (major byte, arg uint64, indefinite bool, rest []byte, err error) {
	if len(data) == 0 {
		return 0, 0, false, nil, errors.New("truncated CBOR")
	}
	major = data[0] >> 5
	info := data[0] & 0x1f
	rest = data[1:]
	switch {
	case info < 24:
		return major, uint64(info), false, rest, nil
	case info == 24:
		if len(rest) < 1 {
			return 0, 0, false, nil, errors.New("truncated CBOR")
		}
		return major, uint64(rest[0]), false, rest[1:], nil
	case info == 25:
		if len(rest) < 2 {
			return 0, 0, false, nil, errors.New("truncated CBOR")
		}
		return major, uint64(binary.BigEndian.Uint16(rest)), false, rest[2:], nil
	case info == 26:
		if len(rest) < 4 {
			return 0, 0, false, nil, errors.New("truncated CBOR")
		}
		return major, uint64(binary.BigEndian.Uint32(rest)), false, rest[4:], nil
	case info == 27:
		if len(rest) < 8 {
			return 0, 0, false, nil, errors.New("truncated CBOR")
		}
		return major, binary.BigEndian.Uint64(rest), false, rest[8:], nil
	case info == 31:
		return major, 0, true, rest, nil
	default:
		return 0, 0, false, nil, fmt.Errorf("unsupported CBOR additional info %d", info)
	}
}

func cborValue(data []byte, depth int) (any, []byte, error) {
	if depth > 16 {
		return nil, nil, errors.New("CBOR nested too deeply")
	}
	major, arg, indefinite, rest, err := cborHead(data)
	if err != nil {
		return nil, nil, err
	}
	switch major {
	case 0:
		if arg > 1<<62 {
			return nil, nil, errors.New("CBOR integer too large")
		}
		return int64(arg), rest, nil
	case 1:
		if arg > 1<<62 {
			return nil, nil, errors.New("CBOR integer too large")
		}
		return -1 - int64(arg), rest, nil
	case 2, 3:
		var chunks [][]byte
		if indefinite {
			for {
				if len(rest) > 0 && rest[0] == 0xff {
					rest = rest[1:]
					break
				}
				chunk, next, err := cborValue(rest, depth+1)
				if err != nil {
					return nil, nil, err
				}
				switch v := chunk.(type) {
				case []byte:
					chunks = append(chunks, v)
				case string:
					chunks = append(chunks, []byte(v))
				default:
					return nil, nil, errors.New("invalid indefinite CBOR string")
				}
				rest = next
			}
		} else {
			if uint64(len(rest)) < arg {
				return nil, nil, errors.New("truncated CBOR string")
			}
			chunks = append(chunks, rest[:arg])
			rest = rest[arg:]
		}
		joined := []byte{}
		for _, c := range chunks {
			joined = append(joined, c...)
		}
		if major == 2 {
			return joined, rest, nil
		}
		return string(joined), rest, nil
	case 4:
		out := []any{}
		for indefinite || uint64(len(out)) < arg {
			if indefinite && len(rest) > 0 && rest[0] == 0xff {
				rest = rest[1:]
				break
			}
			item, next, err := cborValue(rest, depth+1)
			if err != nil {
				return nil, nil, err
			}
			out = append(out, item)
			rest = next
		}
		return out, rest, nil
	case 5:
		out := map[any]any{}
		for indefinite || uint64(len(out)) < arg {
			if indefinite && len(rest) > 0 && rest[0] == 0xff {
				rest = rest[1:]
				break
			}
			key, next, err := cborValue(rest, depth+1)
			if err != nil {
				return nil, nil, err
			}
			value, next2, err := cborValue(next, depth+1)
			if err != nil {
				return nil, nil, err
			}
			out[key] = value
			rest = next2
		}
		return out, rest, nil
	case 7:
		switch {
		case arg == 20:
			return false, rest, nil
		case arg == 21:
			return true, rest, nil
		case arg == 22, arg == 23:
			return nil, rest, nil
		case indefinite:
			return nil, nil, errors.New("unexpected CBOR break")
		default:
			// Floats and other simple values: value is not needed here.
			return float64(arg), rest, nil
		}
	default:
		return nil, nil, fmt.Errorf("unsupported CBOR major type %d", major)
	}
}
