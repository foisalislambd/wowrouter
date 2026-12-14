package store

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"airoute/server/internal/secret"

	"golang.org/x/crypto/bcrypt"
)

// Panel security: optional per-user accounts with roles (RBAC), TOTP
// two-factor (RFC 6238, SHA-1, 6 digits, 30s) and WebAuthn passkeys
// (ES256, attestation "none" only; see httpapi/security_api.go).
//
// Everything here is off by default: with no panel_users rows and no TOTP
// settings, the legacy single panel password keeps working exactly as
// before and its session is an admin session (user_id "" / role "admin").
// The HTTP layer refuses to enable any of this until a panel password is
// set, matching the v1.9 safety model.

const (
	RoleAdmin    = "admin"
	RoleOperator = "operator"
	RoleViewer   = "viewer"
)

// LegacyUserID is the identity of the single panel password.
const LegacyUserID = ""

const (
	legacyTOTPEnabledKey = "panel_totp_enabled"
	legacyTOTPSecretKey  = "panel_totp_secret_cipher"
	legacyTOTPLastKey    = "panel_totp_last_counter"
	totpPendingPrefix    = "panel_totp_pending_cipher:"
)

// PanelUser is one RBAC account. Password hashes and TOTP secrets never
// leave the store.
type PanelUser struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	Role        string `json:"role"`
	TOTPEnabled bool   `json:"totpEnabled"`
	CreatedAt   string `json:"createdAt"`
}

// PanelPasskey is one registered WebAuthn credential. X/Y are the P-256
// public key coordinates; they are not secret but are not sent to the panel.
type PanelPasskey struct {
	ID           string `json:"id"`
	UserID       string `json:"userId"`
	CredentialID string `json:"credentialId"` // base64url
	Name         string `json:"name"`
	SignCount    uint32 `json:"signCount"`
	CreatedAt    string `json:"createdAt"`
	X            []byte `json:"-"`
	Y            []byte `json:"-"`
}

func ValidRole(role string) bool {
	return role == RoleAdmin || role == RoleOperator || role == RoleViewer
}

// ensureSecurityTables creates the security tables and the session columns
// lazily. It is safe to call on every use: CREATE IF NOT EXISTS plus a
// pragma check before ALTER, and the store uses a single SQLite connection
// so calls are serialised.
func (s *Store) ensureSecurityTables() error {
	// Fast path: once the tables and session columns exist this is two
	// reads, so per-request callers (SessionInfo) do not write.
	var tables int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'
		AND name IN ('panel_users', 'panel_passkeys', 'panel_challenges')`).Scan(&tables); err == nil && tables == 3 {
		cols, err := s.sessionColumns()
		if err == nil && cols["user_id"] && cols["role"] {
			return nil
		}
	}
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS panel_users (
  id TEXT PRIMARY KEY,
  username TEXT NOT NULL UNIQUE COLLATE NOCASE,
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL,
  totp_secret_cipher TEXT NOT NULL DEFAULT '',
  totp_enabled INTEGER NOT NULL DEFAULT 0,
  totp_last_counter INTEGER NOT NULL DEFAULT -1,
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS panel_passkeys (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL DEFAULT '',
  credential_id TEXT NOT NULL UNIQUE,
  public_key_x BLOB NOT NULL,
  public_key_y BLOB NOT NULL,
  sign_count INTEGER NOT NULL DEFAULT 0,
  name TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS panel_challenges (
  token_hash TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  user_id TEXT NOT NULL DEFAULT '',
  challenge TEXT NOT NULL DEFAULT '',
  expires_at TEXT NOT NULL
);`)
	if err != nil {
		return err
	}
	cols, err := s.sessionColumns()
	if err != nil {
		return err
	}
	for _, col := range []struct{ name, ddl string }{
		{"user_id", `ALTER TABLE panel_sessions ADD COLUMN user_id TEXT NOT NULL DEFAULT ''`},
		{"role", `ALTER TABLE panel_sessions ADD COLUMN role TEXT NOT NULL DEFAULT ''`},
	} {
		if cols[col.name] {
			continue
		}
		if _, err := s.db.Exec(col.ddl); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}
	return nil
}

func (s *Store) sessionColumns() (map[string]bool, error) {
	rows, err := s.db.Query(`PRAGMA table_info(panel_sessions)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &typ, &notNull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols[name] = true
	}
	return cols, rows.Err()
}

// --- users ---------------------------------------------------------------

func validateUsername(username string) error {
	if len(username) < 3 || len(username) > 64 {
		return errString("username must be 3 to 64 characters")
	}
	for _, r := range username {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '.' || r == '_' || r == '-'
		if !ok {
			return errString("username may only use letters, numbers, dot, underscore, and dash")
		}
	}
	return nil
}

func (s *Store) CreatePanelUser(username, password, role string) (PanelUser, error) {
	if err := s.ensureSecurityTables(); err != nil {
		return PanelUser{}, err
	}
	username = strings.TrimSpace(username)
	if err := validateUsername(username); err != nil {
		return PanelUser{}, err
	}
	if !ValidRole(role) {
		return PanelUser{}, errString("role must be admin, operator, or viewer")
	}
	if err := validatePassword(password); err != nil {
		return PanelUser{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return PanelUser{}, err
	}
	id, err := newID()
	if err != nil {
		return PanelUser{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.db.Exec(`INSERT INTO panel_users (id, username, password_hash, role, created_at) VALUES (?, ?, ?, ?, ?)`,
		id, username, string(hash), role, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return PanelUser{}, errString("that username is already taken")
		}
		return PanelUser{}, err
	}
	return PanelUser{ID: id, Username: username, Role: role, CreatedAt: now}, nil
}

func (s *Store) ListPanelUsers() ([]PanelUser, error) {
	if err := s.ensureSecurityTables(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, username, role, totp_enabled, created_at FROM panel_users ORDER BY username COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PanelUser{}
	for rows.Next() {
		var u PanelUser
		var totp int
		if err := rows.Scan(&u.ID, &u.Username, &u.Role, &totp, &u.CreatedAt); err != nil {
			return nil, err
		}
		u.TOTPEnabled = totp == 1
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) panelUserByID(id string) (PanelUser, error) {
	if err := s.ensureSecurityTables(); err != nil {
		return PanelUser{}, err
	}
	var u PanelUser
	var totp int
	err := s.db.QueryRow(`SELECT id, username, role, totp_enabled, created_at FROM panel_users WHERE id = ?`, id).
		Scan(&u.ID, &u.Username, &u.Role, &totp, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return PanelUser{}, ErrNotFound
	}
	u.TOTPEnabled = totp == 1
	return u, err
}

// PanelUserByID returns one user (never the legacy identity).
func (s *Store) PanelUserByID(id string) (PanelUser, error) { return s.panelUserByID(id) }

func (s *Store) adminCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM panel_users WHERE role = ?`, RoleAdmin).Scan(&n)
	return n, err
}

// UpdatePanelUser changes username/role and, when password is non-empty,
// the password. The last admin cannot be demoted.
func (s *Store) UpdatePanelUser(id, username, role, password string) (PanelUser, error) {
	current, err := s.panelUserByID(id)
	if err != nil {
		return PanelUser{}, err
	}
	username = strings.TrimSpace(username)
	if username == "" {
		username = current.Username
	}
	if err := validateUsername(username); err != nil {
		return PanelUser{}, err
	}
	if role == "" {
		role = current.Role
	}
	if !ValidRole(role) {
		return PanelUser{}, errString("role must be admin, operator, or viewer")
	}
	if current.Role == RoleAdmin && role != RoleAdmin {
		n, err := s.adminCount()
		if err != nil {
			return PanelUser{}, err
		}
		if n <= 1 {
			return PanelUser{}, errString("cannot demote the last admin")
		}
	}
	if password != "" {
		if err := validatePassword(password); err != nil {
			return PanelUser{}, err
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return PanelUser{}, err
		}
		if _, err := s.db.Exec(`UPDATE panel_users SET password_hash = ? WHERE id = ?`, string(hash), id); err != nil {
			return PanelUser{}, err
		}
		// A password change signs that user out everywhere.
		_, _ = s.db.Exec(`DELETE FROM panel_sessions WHERE user_id = ?`, id)
	}
	_, err = s.db.Exec(`UPDATE panel_users SET username = ?, role = ? WHERE id = ?`, username, role, id)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return PanelUser{}, errString("that username is already taken")
		}
		return PanelUser{}, err
	}
	// Keep live sessions in step with a role change.
	_, _ = s.db.Exec(`UPDATE panel_sessions SET role = ? WHERE user_id = ?`, role, id)
	return s.panelUserByID(id)
}

// DeletePanelUser removes a user, their passkeys, challenges and sessions.
// The last admin cannot be deleted.
func (s *Store) DeletePanelUser(id string) error {
	current, err := s.panelUserByID(id)
	if err != nil {
		return err
	}
	if current.Role == RoleAdmin {
		n, err := s.adminCount()
		if err != nil {
			return err
		}
		if n <= 1 {
			return errString("cannot delete the last admin")
		}
	}
	for _, q := range []string{
		`DELETE FROM panel_passkeys WHERE user_id = ?`,
		`DELETE FROM panel_challenges WHERE user_id = ?`,
		`DELETE FROM panel_sessions WHERE user_id = ?`,
		`DELETE FROM panel_users WHERE id = ?`,
	} {
		if _, err := s.db.Exec(q, id); err != nil {
			return err
		}
	}
	_ = s.deleteSetting(totpPendingPrefix + id)
	return nil
}

// dummyHash lets unknown usernames cost the same bcrypt compare as known
// ones, so login timing does not reveal which usernames exist.
const dummyHash = "$2a$10$N9qo8uLOickgx2ZMRZoMyeIjZAgcfl7p92ldGxad68LJZdL17lhWy"

// AuthenticatePanel checks a login attempt. An empty username (or "admin"
// when no such user exists) means the legacy single panel password, which
// is an admin. It returns the identity's user id ("" for legacy) and role.
func (s *Store) AuthenticatePanel(username, password string) (userID, role string, err error) {
	if err := s.ensureSecurityTables(); err != nil {
		return "", "", err
	}
	username = strings.TrimSpace(username)
	if username != "" {
		var id, hash, userRole string
		qerr := s.db.QueryRow(`SELECT id, password_hash, role FROM panel_users WHERE username = ? COLLATE NOCASE`, username).
			Scan(&id, &hash, &userRole)
		if qerr == nil {
			if err := checkPassword(hash, password); err != nil {
				return "", "", err
			}
			return id, userRole, nil
		}
		if !errors.Is(qerr, sql.ErrNoRows) {
			return "", "", qerr
		}
		if !strings.EqualFold(username, "admin") {
			_ = bcrypt.CompareHashAndPassword([]byte(dummyHash), []byte(password))
			return "", "", ErrPanelPassword
		}
		// "admin" with no such user falls through to the legacy password.
	}
	if err := s.CheckPanelPassword(password); err != nil {
		return "", "", err
	}
	return LegacyUserID, RoleAdmin, nil
}

// CheckIdentityPassword verifies the password of one identity (legacy when
// userID is "").
func (s *Store) CheckIdentityPassword(userID, password string) error {
	if userID == LegacyUserID {
		return s.CheckPanelPassword(password)
	}
	if err := s.ensureSecurityTables(); err != nil {
		return err
	}
	var hash string
	err := s.db.QueryRow(`SELECT password_hash FROM panel_users WHERE id = ?`, userID).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return checkPassword(hash, password)
}

// IdentityRole returns the current role of an identity (legacy = admin).
func (s *Store) IdentityRole(userID string) (string, error) {
	if userID == LegacyUserID {
		return RoleAdmin, nil
	}
	u, err := s.panelUserByID(userID)
	if err != nil {
		return "", err
	}
	return u.Role, nil
}

// IdentityName is the display name used in otpauth URLs / WebAuthn user.
func (s *Store) IdentityName(userID string) (string, error) {
	if userID == LegacyUserID {
		return "admin", nil
	}
	u, err := s.panelUserByID(userID)
	if err != nil {
		return "", err
	}
	return u.Username, nil
}

// --- sessions with identity ----------------------------------------------

// CreateSessionFor stores a session for an identity and returns the raw
// cookie token. Legacy sessions pass userID "" and role "admin".
func (s *Store) CreateSessionFor(userID, role string, ttl time.Duration) (string, time.Time, error) {
	if err := s.ensureSecurityTables(); err != nil {
		return "", time.Time{}, err
	}
	if ttl <= 0 {
		ttl = 14 * 24 * time.Hour
	}
	if role == "" {
		role = RoleAdmin
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	token := hex.EncodeToString(raw)
	expires := time.Now().UTC().Add(ttl)
	_, err := s.db.Exec(`INSERT INTO panel_sessions (token_hash, expires_at, user_id, role) VALUES (?, ?, ?, ?)`,
		hashKey(token), expires.Format(time.RFC3339), userID, role)
	if err != nil {
		return "", time.Time{}, err
	}
	_, _ = s.db.Exec(`DELETE FROM panel_sessions WHERE expires_at < ?`, time.Now().UTC().Format(time.RFC3339))
	return token, expires, nil
}

// SessionInfo resolves a cookie token to its identity. A session with no
// stored role (created before RBAC, or by OIDC) is a legacy admin session.
func (s *Store) SessionInfo(token string) (userID, role string, ok bool, err error) {
	if token == "" {
		return "", "", false, nil
	}
	if err := s.ensureSecurityTables(); err != nil {
		return "", "", false, err
	}
	sum := hashKey(token)
	var stored, expires string
	err = s.db.QueryRow(`SELECT token_hash, expires_at, user_id, role FROM panel_sessions WHERE token_hash = ?`, sum).
		Scan(&stored, &expires, &userID, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	if subtle.ConstantTimeCompare([]byte(sum), []byte(stored)) != 1 {
		return "", "", false, nil
	}
	when, perr := time.Parse(time.RFC3339, expires)
	if perr != nil || time.Now().After(when) {
		_, _ = s.db.Exec(`DELETE FROM panel_sessions WHERE token_hash = ?`, sum)
		return "", "", false, nil
	}
	if role == "" {
		role = RoleAdmin
	}
	return userID, role, true, nil
}

// --- one-time challenges ---------------------------------------------------

// CreateChallenge issues a one-time token for kind ("totp-login",
// "passkey-register", "passkey-login"). Only the token hash is stored; the
// challenge value (e.g. the WebAuthn challenge, base64url) is kept so the
// verify step can compare it with what the browser signed.
func (s *Store) CreateChallenge(kind, userID, challenge string, ttl time.Duration) (string, error) {
	if err := s.ensureSecurityTables(); err != nil {
		return "", err
	}
	if ttl <= 0 || ttl > 10*time.Minute {
		ttl = 5 * time.Minute
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	_, _ = s.db.Exec(`DELETE FROM panel_challenges WHERE expires_at < ?`, time.Now().UTC().Format(time.RFC3339))
	_, err := s.db.Exec(`INSERT INTO panel_challenges (token_hash, kind, user_id, challenge, expires_at) VALUES (?, ?, ?, ?, ?)`,
		hashKey(token), kind, userID, challenge, time.Now().UTC().Add(ttl).Format(time.RFC3339))
	if err != nil {
		return "", err
	}
	return token, nil
}

// ConsumeChallenge redeems a token exactly once. The DELETE ... RETURNING
// is a single atomic statement, so concurrent presentations of the same
// token (TOTP/passkey login replay) redeem at most once; the row is gone
// whether or not it turns out valid, so it can never be replayed.
func (s *Store) ConsumeChallenge(token, kind string) (userID, challenge string, err error) {
	if err := s.ensureSecurityTables(); err != nil {
		return "", "", err
	}
	if token == "" {
		return "", "", errString("missing or expired challenge; start again")
	}
	var storedKind, expires string
	err = s.db.QueryRow(`DELETE FROM panel_challenges WHERE token_hash = ?
		RETURNING kind, user_id, challenge, expires_at`, hashKey(token)).
		Scan(&storedKind, &userID, &challenge, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", errString("missing or expired challenge; start again")
	}
	if err != nil {
		return "", "", err
	}
	when, perr := time.Parse(time.RFC3339, expires)
	if perr != nil || time.Now().After(when) || storedKind != kind {
		return "", "", errString("missing or expired challenge; start again")
	}
	return userID, challenge, nil
}

// --- TOTP (RFC 4226 / 6238) -----------------------------------------------

var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// hotp is RFC 4226 HOTP with SHA-1.
func hotp(secret []byte, counter uint64, digits int) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset])&0x7f)<<24 | uint32(sum[offset+1])<<16 |
		uint32(sum[offset+2])<<8 | uint32(sum[offset+3])
	mod := uint32(1)
	for i := 0; i < digits; i++ {
		mod *= 10
	}
	return fmt.Sprintf("%0*d", digits, value%mod)
}

func totpAt(secret []byte, at time.Time) string {
	return hotp(secret, uint64(at.Unix()/30), 6)
}

// matchTOTP checks code against the ±1 step window and returns the matched
// counter, or -1. Codes must be exactly 6 digits.
func matchTOTP(secret []byte, code string, at time.Time) int64 {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return -1
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return -1
		}
	}
	counter := at.Unix() / 30
	for _, delta := range []int64{-1, 0, 1} {
		c := counter + delta
		if c < 0 {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(hotp(secret, uint64(c), 6)), []byte(code)) == 1 {
			return c
		}
	}
	return -1
}

func (s *Store) totpState(userID string) (enabled bool, secretB32 string, lastCounter int64, err error) {
	if err := s.ensureSecurityTables(); err != nil {
		return false, "", -1, err
	}
	if userID == LegacyUserID {
		on, err := s.setting(legacyTOTPEnabledKey)
		if err != nil {
			return false, "", -1, err
		}
		cipher, err := s.setting(legacyTOTPSecretKey)
		if err != nil {
			return false, "", -1, err
		}
		last := int64(-1)
		if raw, err := s.setting(legacyTOTPLastKey); err == nil && raw != "" {
			fmt.Sscan(raw, &last)
		}
		plain, err := secret.Open(s.key, cipher)
		return on == "1" && plain != "", plain, last, err
	}
	var cipher string
	var on int
	err = s.db.QueryRow(`SELECT totp_enabled, totp_secret_cipher, totp_last_counter FROM panel_users WHERE id = ?`, userID).
		Scan(&on, &cipher, &lastCounter)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", -1, ErrNotFound
	}
	if err != nil {
		return false, "", -1, err
	}
	plain, err := secret.Open(s.key, cipher)
	return on == 1 && plain != "", plain, lastCounter, err
}

// TOTPEnabled reports whether an identity must present a code at login.
func (s *Store) TOTPEnabled(userID string) (bool, error) {
	enabled, _, _, err := s.totpState(userID)
	return enabled, err
}

func (s *Store) setTOTPLastCounter(userID string, counter int64) error {
	if userID == LegacyUserID {
		return s.setSetting(legacyTOTPLastKey, fmt.Sprint(counter))
	}
	_, err := s.db.Exec(`UPDATE panel_users SET totp_last_counter = ? WHERE id = ?`, counter, userID)
	return err
}

// advanceTOTPCounter sets the last-accepted counter only if it is still
// behind counter. It reports whether this call won the advance.
func (s *Store) advanceTOTPCounter(userID string, counter int64) (bool, error) {
	if userID == LegacyUserID {
		res, err := s.db.Exec(`UPDATE app_settings SET value = ?
			WHERE key = ? AND CAST(value AS INTEGER) < ?`,
			fmt.Sprint(counter), legacyTOTPLastKey, counter)
		if err != nil {
			return false, err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			return true, nil
		}
		// No row yet (enabled before the counter was recorded): insert
		// only if still absent, so a concurrent winner is not clobbered.
		res, err = s.db.Exec(`INSERT INTO app_settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO NOTHING`, legacyTOTPLastKey, fmt.Sprint(counter))
		if err != nil {
			return false, err
		}
		n, _ := res.RowsAffected()
		return n == 1, nil
	}
	res, err := s.db.Exec(`UPDATE panel_users SET totp_last_counter = ?
		WHERE id = ? AND totp_last_counter < ?`, counter, userID, counter)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

// EnrollTOTP creates a pending secret for an identity and returns the
// base32 secret and otpauth:// URL once. Nothing is enabled until
// ConfirmTOTP proves the authenticator has it; re-enrolling replaces the
// pending secret and leaves any enabled secret untouched.
func (s *Store) EnrollTOTP(userID string) (secretB32, otpauthURL string, err error) {
	if err := s.ensureSecurityTables(); err != nil {
		return "", "", err
	}
	name, err := s.IdentityName(userID)
	if err != nil {
		return "", "", err
	}
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	secretB32 = base32NoPad.EncodeToString(raw)
	cipher, err := secret.Seal(s.key, secretB32)
	if err != nil {
		return "", "", err
	}
	if err := s.setSetting(totpPendingPrefix+userID, cipher); err != nil {
		return "", "", err
	}
	label := url.PathEscape("WowRouter:" + name)
	otpauthURL = "otpauth://totp/" + label + "?secret=" + secretB32 +
		"&issuer=WowRouter&algorithm=SHA1&digits=6&period=30"
	return secretB32, otpauthURL, nil
}

func decodeTOTPSecret(secretB32 string) ([]byte, error) {
	return base32NoPad.DecodeString(strings.ToUpper(strings.TrimSpace(secretB32)))
}

// ConfirmTOTP enables TOTP for an identity after a valid code from the
// pending secret. The matched counter is recorded so the same code cannot
// be replayed at login.
func (s *Store) ConfirmTOTP(userID, code string) error {
	return s.confirmTOTPAt(userID, code, time.Now())
}

func (s *Store) confirmTOTPAt(userID, code string, at time.Time) error {
	if err := s.ensureSecurityTables(); err != nil {
		return err
	}
	cipher, err := s.setting(totpPendingPrefix + userID)
	if err != nil {
		return err
	}
	if cipher == "" {
		return errString("start TOTP enrolment first")
	}
	plain, err := secret.Open(s.key, cipher)
	if err != nil {
		return err
	}
	raw, err := decodeTOTPSecret(plain)
	if err != nil {
		return err
	}
	counter := matchTOTP(raw, code, at)
	if counter < 0 {
		return errString("that code does not match; check the authenticator and try again")
	}
	if userID == LegacyUserID {
		if err := s.setSetting(legacyTOTPSecretKey, cipher); err != nil {
			return err
		}
		if err := s.setSetting(legacyTOTPEnabledKey, "1"); err != nil {
			return err
		}
	} else {
		if _, err := s.db.Exec(`UPDATE panel_users SET totp_secret_cipher = ?, totp_enabled = 1 WHERE id = ?`, cipher, userID); err != nil {
			return err
		}
	}
	if err := s.setTOTPLastCounter(userID, counter); err != nil {
		return err
	}
	return s.deleteSetting(totpPendingPrefix + userID)
}

// VerifyTOTP checks a login code and advances the replay guard. A code at
// or before the last accepted counter is rejected even inside the window.
func (s *Store) VerifyTOTP(userID, code string) error {
	return s.verifyTOTPAt(userID, code, time.Now())
}

func (s *Store) verifyTOTPAt(userID, code string, at time.Time) error {
	enabled, secretB32, last, err := s.totpState(userID)
	if err != nil {
		return err
	}
	if !enabled {
		return errString("TOTP is not enabled for this account")
	}
	raw, err := decodeTOTPSecret(secretB32)
	if err != nil {
		return err
	}
	counter := matchTOTP(raw, code, at)
	if counter < 0 || counter <= last {
		return errString("that code does not match; check the authenticator and try again")
	}
	// Advance the replay guard atomically: concurrent presentations of
	// the same code (two challenges from two password logins) must
	// succeed at most once, so the check-and-set is one conditional
	// UPDATE, not the read above.
	advanced, err := s.advanceTOTPCounter(userID, counter)
	if err != nil {
		return err
	}
	if !advanced {
		return errString("that code does not match; check the authenticator and try again")
	}
	return nil
}

// DisableTOTP turns TOTP off; it requires the identity's password and a
// fresh code.
func (s *Store) DisableTOTP(userID, password, code string) error {
	if err := s.CheckIdentityPassword(userID, password); err != nil {
		return err
	}
	if err := s.VerifyTOTP(userID, code); err != nil {
		return err
	}
	if userID == LegacyUserID {
		_ = s.deleteSetting(legacyTOTPEnabledKey)
		_ = s.deleteSetting(legacyTOTPSecretKey)
		_ = s.deleteSetting(legacyTOTPLastKey)
	} else {
		if _, err := s.db.Exec(`UPDATE panel_users SET totp_enabled = 0, totp_secret_cipher = '', totp_last_counter = -1 WHERE id = ?`, userID); err != nil {
			return err
		}
	}
	return s.deleteSetting(totpPendingPrefix + userID)
}

// --- passkeys ---------------------------------------------------------------

func (s *Store) CreatePasskey(userID string, credentialID, x, y []byte, signCount uint32, name string) (PanelPasskey, error) {
	if err := s.ensureSecurityTables(); err != nil {
		return PanelPasskey{}, err
	}
	if len(credentialID) == 0 || len(x) != 32 || len(y) != 32 {
		return PanelPasskey{}, errString("invalid passkey credential")
	}
	name = strings.TrimSpace(name)
	if len(name) > 80 {
		name = name[:80]
	}
	if name == "" {
		name = "Passkey"
	}
	id, err := newID()
	if err != nil {
		return PanelPasskey{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	credB64 := base64.RawURLEncoding.EncodeToString(credentialID)
	_, err = s.db.Exec(`INSERT INTO panel_passkeys (id, user_id, credential_id, public_key_x, public_key_y, sign_count, name, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, userID, credB64, x, y, signCount, name, now)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return PanelPasskey{}, errString("that passkey is already registered")
		}
		return PanelPasskey{}, err
	}
	return PanelPasskey{ID: id, UserID: userID, CredentialID: credB64, Name: name, SignCount: signCount, CreatedAt: now, X: x, Y: y}, nil
}

func scanPasskey(row interface{ Scan(...any) error }) (PanelPasskey, error) {
	var p PanelPasskey
	var count int64
	err := row.Scan(&p.ID, &p.UserID, &p.CredentialID, &p.X, &p.Y, &count, &p.Name, &p.CreatedAt)
	p.SignCount = uint32(count)
	return p, err
}

const passkeyCols = `id, user_id, credential_id, public_key_x, public_key_y, sign_count, name, created_at`

func (s *Store) ListPasskeys(userID string) ([]PanelPasskey, error) {
	if err := s.ensureSecurityTables(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT `+passkeyCols+` FROM panel_passkeys WHERE user_id = ? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PanelPasskey{}
	for rows.Next() {
		p, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// PasskeyByCredentialID finds a credential for login, whoever owns it.
func (s *Store) PasskeyByCredentialID(credentialID []byte) (PanelPasskey, error) {
	if err := s.ensureSecurityTables(); err != nil {
		return PanelPasskey{}, err
	}
	credB64 := base64.RawURLEncoding.EncodeToString(credentialID)
	p, err := scanPasskey(s.db.QueryRow(`SELECT `+passkeyCols+` FROM panel_passkeys WHERE credential_id = ?`, credB64))
	if errors.Is(err, sql.ErrNoRows) {
		return PanelPasskey{}, ErrNotFound
	}
	return p, err
}

// DeletePasskey removes one of the identity's own passkeys.
func (s *Store) DeletePasskey(userID, id string) error {
	if err := s.ensureSecurityTables(); err != nil {
		return err
	}
	res, err := s.db.Exec(`DELETE FROM panel_passkeys WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdatePasskeySignCount records an assertion counter, rejecting a
// regression when both counters are non-zero (a cloned-authenticator
// signal). Authenticators that always report 0 are accepted, but a 0
// never overwrites a stored non-zero counter: that would re-arm replay
// of an older assertion. The update is conditional so concurrent
// assertions cannot both pass with the same counter.
func (s *Store) UpdatePasskeySignCount(id string, count uint32) error {
	if err := s.ensureSecurityTables(); err != nil {
		return err
	}
	if count == 0 {
		var stored int64
		err := s.db.QueryRow(`SELECT sign_count FROM panel_passkeys WHERE id = ?`, id).Scan(&stored)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	res, err := s.db.Exec(`UPDATE panel_passkeys SET sign_count = ?
		WHERE id = ? AND (sign_count = 0 OR sign_count < ?)`, count, id, count)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		return nil
	}
	var stored int64
	err = s.db.QueryRow(`SELECT sign_count FROM panel_passkeys WHERE id = ?`, id).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return errString("passkey sign counter went backwards; sign-in rejected")
}
