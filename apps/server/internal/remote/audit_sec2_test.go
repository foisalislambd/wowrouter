package remote

import (
	"encoding/base64"
	"testing"
)

func TestAuditDecryptBundleBadNonceLength(t *testing.T) {
	bundle, err := EncryptBundle([]byte(`{"version":1}`), "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	bundle.Nonce = base64.StdEncoding.EncodeToString([]byte("short"))
	defer func() {
		if recover() != nil {
			t.Fatal("DecryptBundle panicked on short nonce")
		}
	}()
	if _, err := DecryptBundle(bundle, "correct horse battery"); err == nil {
		t.Fatal("short nonce accepted")
	}
	bundle2, _ := EncryptBundle([]byte(`{"version":1}`), "correct horse battery")
	bundle2.Salt = base64.StdEncoding.EncodeToString([]byte("x"))
	if _, err := DecryptBundle(bundle2, "correct horse battery"); err == nil {
		t.Fatal("short salt accepted")
	}
}
