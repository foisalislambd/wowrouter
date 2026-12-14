package store

import (
	"path/filepath"
	"testing"
	"time"

	"airoute/server/internal/secret"
)

func securityTestStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	key, err := secret.LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := Open(filepath.Join(dir, "airoute.db"), key)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// RFC 4226 Appendix D and RFC 6238 Appendix B (SHA-1) known values.
func TestTOTPVectors(t *testing.T) {
	secretBytes := []byte("12345678901234567890")
	hotpWant := []string{"755224", "287082", "359152", "969429", "338314",
		"254676", "287922", "162583", "399871", "520489"}
	for counter, want := range hotpWant {
		if got := hotp(secretBytes, uint64(counter), 6); got != want {
			t.Fatalf("HOTP counter %d = %s, want %s", counter, got, want)
		}
	}
	// RFC 6238 SHA-1, 8 digits; our 6-digit code is the low 6.
	totpWant := map[int64]string{
		59:          "94287082",
		1111111109:  "07081804",
		1111111111:  "14050471",
		1234567890:  "89005924",
		2000000000:  "69279037",
		20000000000: "65353130",
	}
	for unix, want := range totpWant {
		counter := uint64(unix / 30)
		if got := hotp(secretBytes, counter, 8); got != want {
			t.Fatalf("TOTP at %d = %s, want %s", unix, got, want)
		}
		if got := totpAt(secretBytes, time.Unix(unix, 0)); got != want[2:] {
			t.Fatalf("6-digit TOTP at %d = %s, want %s", unix, got, want[2:])
		}
	}
}

func TestSecurityTOTPEnrollConfirmReplay(t *testing.T) {
	db := securityTestStore(t)
	if err := db.ConfigurePanelAuth(true, "local-pass", ""); err != nil {
		t.Fatal(err)
	}
	secretB32, otpauth, err := db.EnrollTOTP(LegacyUserID)
	if err != nil {
		t.Fatal(err)
	}
	if secretB32 == "" || len(otpauth) < 20 || otpauth[:15] != "otpauth://totp/" {
		t.Fatalf("enroll returned %q %q", secretB32, otpauth)
	}
	if on, _ := db.TOTPEnabled(LegacyUserID); on {
		t.Fatal("TOTP enabled before confirm")
	}
	raw, err := decodeTOTPSecret(secretB32)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	code := totpAt(raw, at)
	if err := db.confirmTOTPAt(LegacyUserID, "000000", at); err == nil && code != "000000" {
		t.Fatal("confirm accepted a wrong code")
	}
	if err := db.confirmTOTPAt(LegacyUserID, code, at); err != nil {
		t.Fatal(err)
	}
	if on, _ := db.TOTPEnabled(LegacyUserID); !on {
		t.Fatal("TOTP not enabled after confirm")
	}
	// The confirm code itself cannot be replayed at login.
	if err := db.verifyTOTPAt(LegacyUserID, code, at); err == nil {
		t.Fatal("replay of confirm code accepted")
	}
	// Next step works, then replaying it does not.
	next := at.Add(30 * time.Second)
	nextCode := totpAt(raw, next)
	if err := db.verifyTOTPAt(LegacyUserID, nextCode, next); err != nil {
		t.Fatal(err)
	}
	if err := db.verifyTOTPAt(LegacyUserID, nextCode, next); err == nil {
		t.Fatal("replay accepted")
	}
	// Window: a code one step behind "now" is inside ±1 but the replay
	// guard (last counter) still rejects anything already passed.
	if err := db.verifyTOTPAt(LegacyUserID, code, next); err == nil {
		t.Fatal("old code accepted after counter advanced")
	}
	// Disable needs password + a fresh code.
	fresh := next.Add(30 * time.Second)
	if err := db.DisableTOTP(LegacyUserID, "wrong-pass", totpAt(raw, fresh)); err == nil {
		t.Fatal("disable accepted wrong password")
	}
	// DisableTOTP uses wall-clock now; use a code valid now (counter has
	// advanced past confirm/next only if the test crossed steps, so step
	// the guard back first via a fresh enrolment-free path).
	if _, _, last, err := db.totpState(LegacyUserID); err == nil && last > time.Now().Unix()/30 {
		if err := db.setTOTPLastCounter(LegacyUserID, time.Now().Unix()/30-1); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.DisableTOTP(LegacyUserID, "local-pass", totpAt(raw, time.Now())); err != nil {
		t.Fatal(err)
	}
	if on, _ := db.TOTPEnabled(LegacyUserID); on {
		t.Fatal("TOTP still enabled after disable")
	}
}

func TestSecurityUserCRUDLastAdmin(t *testing.T) {
	db := securityTestStore(t)
	if _, err := db.CreatePanelUser("ab", "password-1", RoleAdmin); err == nil {
		t.Fatal("short username accepted")
	}
	if _, err := db.CreatePanelUser("bad name", "password-1", RoleAdmin); err == nil {
		t.Fatal("username with space accepted")
	}
	if _, err := db.CreatePanelUser("alice", "short", RoleAdmin); err == nil {
		t.Fatal("short password accepted")
	}
	if _, err := db.CreatePanelUser("alice", "password-1", "root"); err == nil {
		t.Fatal("bad role accepted")
	}
	alice, err := db.CreatePanelUser("alice", "password-1", RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreatePanelUser("ALICE", "password-2", RoleViewer); err == nil {
		t.Fatal("duplicate username (case-insensitive) accepted")
	}
	// Last admin cannot be demoted or deleted.
	if _, err := db.UpdatePanelUser(alice.ID, "", RoleViewer, ""); err == nil {
		t.Fatal("demoted the last admin")
	}
	if err := db.DeletePanelUser(alice.ID); err == nil {
		t.Fatal("deleted the last admin")
	}
	bob, err := db.CreatePanelUser("bob", "password-2", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpdatePanelUser(bob.ID, "", RoleAdmin, ""); err != nil {
		t.Fatal(err)
	}
	// Now alice can be demoted.
	if _, err := db.UpdatePanelUser(alice.ID, "", RoleViewer, ""); err != nil {
		t.Fatal(err)
	}
	users, err := db.ListPanelUsers()
	if err != nil || len(users) != 2 {
		t.Fatalf("users = %+v err %v", users, err)
	}
	if err := db.DeletePanelUser(alice.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.DeletePanelUser(bob.ID); err == nil {
		t.Fatal("deleted the last remaining admin")
	}
}

func TestSecurityRBACSessionInfo(t *testing.T) {
	db := securityTestStore(t)
	if err := db.ConfigurePanelAuth(true, "local-pass", ""); err != nil {
		t.Fatal(err)
	}
	// Legacy login is admin.
	userID, role, err := db.AuthenticatePanel("", "local-pass")
	if err != nil || userID != LegacyUserID || role != RoleAdmin {
		t.Fatalf("legacy auth = %q %q %v", userID, role, err)
	}
	if _, _, err := db.AuthenticatePanel("nobody", "local-pass"); err == nil {
		t.Fatal("unknown user authenticated with legacy password")
	}
	viewer, err := db.CreatePanelUser("vera", "password-1", RoleViewer)
	if err != nil {
		t.Fatal(err)
	}
	userID, role, err = db.AuthenticatePanel("vera", "password-1")
	if err != nil || userID != viewer.ID || role != RoleViewer {
		t.Fatalf("viewer auth = %q %q %v", userID, role, err)
	}
	if _, _, err := db.AuthenticatePanel("vera", "local-pass"); err == nil {
		t.Fatal("viewer authenticated with legacy password")
	}
	token, _, err := db.CreateSessionFor(viewer.ID, RoleViewer, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	gotID, gotRole, ok, err := db.SessionInfo(token)
	if err != nil || !ok || gotID != viewer.ID || gotRole != RoleViewer {
		t.Fatalf("SessionInfo = %q %q %v %v", gotID, gotRole, ok, err)
	}
	if valid, err := db.ValidSession(token); err != nil || !valid {
		t.Fatalf("ValidSession = %v %v", valid, err)
	}
	// A pre-RBAC session (CreateSession, no role) reads back as admin.
	legacyToken, _, err := db.CreateSession(time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, gotRole, ok, err := db.SessionInfo(legacyToken); err != nil || !ok || gotRole != RoleAdmin {
		t.Fatalf("legacy SessionInfo role = %q ok %v err %v", gotRole, ok, err)
	}
	// Role change propagates to live sessions; password change kills them.
	if _, err := db.UpdatePanelUser(viewer.ID, "", RoleOperator, ""); err != nil {
		t.Fatal(err)
	}
	if _, gotRole, ok, _ := db.SessionInfo(token); !ok || gotRole != RoleOperator {
		t.Fatalf("role after update = %q ok %v", gotRole, ok)
	}
	if _, err := db.UpdatePanelUser(viewer.ID, "", "", "password-9"); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := db.SessionInfo(token); ok {
		t.Fatal("session survived password change")
	}
	// Challenges are one-time and kind-checked.
	challenge, err := db.CreateChallenge("totp-login", viewer.ID, "", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.ConsumeChallenge(challenge, "passkey-login"); err == nil {
		t.Fatal("challenge accepted for wrong kind")
	}
	if _, _, err := db.ConsumeChallenge(challenge, "totp-login"); err == nil {
		t.Fatal("challenge replayed after failed consume")
	}
}

func TestSecurityPerUserTOTP(t *testing.T) {
	db := securityTestStore(t)
	user, err := db.CreatePanelUser("carol", "password-1", RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	secretB32, _, err := db.EnrollTOTP(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := decodeTOTPSecret(secretB32)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if err := db.confirmTOTPAt(user.ID, totpAt(raw, at), at); err != nil {
		t.Fatal(err)
	}
	if on, _ := db.TOTPEnabled(user.ID); !on {
		t.Fatal("per-user TOTP not enabled")
	}
	if on, _ := db.TOTPEnabled(LegacyUserID); on {
		t.Fatal("legacy TOTP unexpectedly enabled")
	}
	users, err := db.ListPanelUsers()
	if err != nil || len(users) != 1 || !users[0].TOTPEnabled {
		t.Fatalf("users = %+v err %v", users, err)
	}
}
