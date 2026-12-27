package secrets

import (
	"bytes"
	"encoding/base64"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	b, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	enc, _ := b.Seal([]byte("refresh-token"))
	if bytes.Contains(enc, []byte("refresh")) {
		t.Fatal("plaintext leaked into ciphertext")
	}
	dec, err := b.Open(enc)
	if err != nil || string(dec) != "refresh-token" {
		t.Fatalf("%v %q", err, dec)
	}
	enc[len(enc)-1] ^= 1
	if _, err := b.Open(enc); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
	if _, err := New(base64.StdEncoding.EncodeToString([]byte("short"))); err == nil {
		t.Fatal("short key accepted")
	}
}
