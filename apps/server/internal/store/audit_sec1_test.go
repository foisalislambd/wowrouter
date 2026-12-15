package store

import (
	"path/filepath"
	"sync"
	"testing"
	"time"

	"airoute/server/internal/secret"
)

func auditStore(t *testing.T) *Store {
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

// A one-time challenge token must redeem exactly once even when many
// goroutines present it at the same moment (TOTP/passkey login replay).
func TestAuditConsumeChallengeConcurrentOnce(t *testing.T) {
	db := auditStore(t)
	token, err := db.CreateChallenge("totp-login", LegacyUserID, "", 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	const n = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, _, err := db.ConsumeChallenge(token, "totp-login")
			results <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	ok := 0
	for err := range results {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("challenge redeemed %d times, want exactly 1", ok)
	}
}

// The same TOTP code presented concurrently (two challenges obtained after
// password login) must succeed at most once: the replay counter advance
// has to be atomic, not read-check-write.
func TestAuditVerifyTOTPConcurrentReplay(t *testing.T) {
	db := auditStore(t)
	secretB32, _, err := db.EnrollTOTP(LegacyUserID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := decodeTOTPSecret(secretB32)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := db.confirmTOTPAt(LegacyUserID, totpAt(raw, now), now); err != nil {
		t.Fatal(err)
	}
	// Next-step code is inside the ±1 window and past the confirm counter.
	code := totpAt(raw, now.Add(30*time.Second))
	const n = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results <- db.verifyTOTPAt(LegacyUserID, code, now)
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	ok := 0
	for err := range results {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("TOTP code accepted %d times concurrently, want exactly 1", ok)
	}
}

// A passkey assertion with sign count 0 must not reset a stored non-zero
// counter (that would re-arm cloned-authenticator replay).
func TestAuditPasskeySignCountZeroDoesNotReset(t *testing.T) {
	db := auditStore(t)
	x := make([]byte, 32)
	y := make([]byte, 32)
	x[31], y[31] = 1, 2
	pk, err := db.CreatePasskey(LegacyUserID, []byte("cred-1"), x, y, 5, "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.UpdatePasskeySignCount(pk.ID, 0); err != nil {
		t.Fatal(err)
	}
	got, err := db.PasskeyByCredentialID([]byte("cred-1"))
	if err != nil {
		t.Fatal(err)
	}
	if got.SignCount != 5 {
		t.Fatalf("sign count reset to %d, want 5 preserved", got.SignCount)
	}
	if err := db.UpdatePasskeySignCount(pk.ID, 5); err == nil {
		t.Fatal("replayed sign count 5 accepted after zero-count assertion")
	}
}
