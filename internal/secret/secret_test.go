package secret

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSealerRoundTripAndTamper(t *testing.T) {
	key := bytes.Repeat([]byte{7}, KeySize)
	s, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	blob, err := s.Seal([]byte("rtsp://admin:secret@camera/main"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := s.Open(blob)
	if err != nil || string(plain) != "rtsp://admin:secret@camera/main" {
		t.Fatalf("open: %q %v", plain, err)
	}
	blob[len(blob)-1] ^= 0xff
	if _, err := s.Open(blob); err == nil {
		t.Fatal("tampered ciphertext must fail")
	}
	blob[0] ^= 0xff
	if _, err := s.Open(blob); err == nil {
		t.Fatal("tampered magic must fail")
	}
}

func TestBackupEncryption(t *testing.T) {
	plain := []byte(`{"secret":"camera-password"}`)
	blob, err := SealBackup("correct horse battery", plain, 120000)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("camera-password")) {
		t.Fatal("plaintext leaked into backup envelope")
	}
	out, err := OpenBackup("correct horse battery", blob)
	if err != nil || !bytes.Equal(out, plain) {
		t.Fatalf("open backup: %q %v", out, err)
	}
	if _, err := OpenBackup("wrong passphrase", blob); err == nil {
		t.Fatal("wrong passphrase must fail")
	}
	if _, err := SealBackup("short", plain, 0); err == nil {
		t.Fatal("short backup passphrase must fail")
	}
}

func TestKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "master.key")
	k1, err := LoadOrCreateKey(path)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("key permissions = %o, want 600", info.Mode().Perm())
	}
	k2, err := LoadOrCreateKey(path)
	if err != nil || !bytes.Equal(k1, k2) {
		t.Fatal("key must be stable")
	}
}
