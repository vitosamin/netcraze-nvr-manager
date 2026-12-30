package auth

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
)

func TestPasswordHash(t *testing.T) {
	h, err := HashPassword("correct-horse-42")
	if err != nil {
		t.Fatal(err)
	}
	if h == "correct-horse-42" || len(h) < 40 {
		t.Fatal("password must be stored as a salted hash")
	}
	if !VerifyPassword(h, "correct-horse-42") {
		t.Fatal("correct password rejected")
	}
	if VerifyPassword(h, "wrong-password") {
		t.Fatal("wrong password accepted")
	}
	if VerifyPassword("", "anything") {
		t.Fatal("empty hash must never verify")
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("short password must be rejected")
	}
}

func TestSessionsAndRevocation(t *testing.T) {
	s := NewSessions(time.Hour)
	tok1, sess1, err := s.Create("alice")
	if err != nil {
		t.Fatal(err)
	}
	if sess1.CSRFToken == "" || len(tok1) < 20 {
		t.Fatal("missing token or CSRF")
	}
	if got, ok := s.Get(tok1); !ok || got.Username != "alice" {
		t.Fatal("session lookup failed")
	}
	tok2, _, _ := s.Create("alice")
	s.DeleteUser("alice", tok1)
	if _, ok := s.Get(tok1); !ok {
		t.Fatal("kept session was revoked")
	}
	if _, ok := s.Get(tok2); ok {
		t.Fatal("other session was not revoked")
	}
	s.Delete(tok1)
	if _, ok := s.Get(tok1); ok {
		t.Fatal("session not deleted")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(3, time.Minute)
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("1.2.3.4"); !ok {
			t.Fatal("unexpected rate limit")
		}
		l.Fail("1.2.3.4")
	}
	if ok, retry := l.Allow("1.2.3.4"); ok || retry <= 0 {
		t.Fatal("expected block with retry delay")
	}
	l.Reset("1.2.3.4")
	if ok, _ := l.Allow("1.2.3.4"); !ok {
		t.Fatal("reset did not clear block")
	}
	if ok, _ := l.Allow("5.6.7.8"); !ok {
		t.Fatal("other IP is blocked")
	}
}

func TestUserStoreAndBootstrap(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.List()) != 0 {
		t.Fatal("fresh store must not silently create users")
	}
	created, err := st.Bootstrap()
	if err != nil || !created {
		t.Fatalf("bootstrap: created=%v err=%v", created, err)
	}
	admin, ok := st.Get("admin")
	if !ok || !admin.MustChangePassword || admin.Role != config.RoleAdmin {
		t.Fatal("bootstrap admin flags wrong")
	}
	path := st.InitialPasswordPath()
	if path == "" {
		t.Fatal("initial password file missing")
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("initial password mode = %o", info.Mode().Perm())
	}
	pass, _ := os.ReadFile(path)
	if _, err := st.Authenticate("admin", string(pass[:len(pass)-1])); err != nil {
		t.Fatal("one-time password does not authenticate")
	}
	viewer, err := st.Create("viewer1", "viewer-password-1", config.RoleViewer)
	if err != nil || viewer.Role != config.RoleViewer {
		t.Fatal(err)
	}
	if _, err := st.Create("viewer1", "viewer-password-1", config.RoleViewer); err == nil {
		t.Fatal("duplicate user accepted")
	}
	if err := st.Delete("admin"); err == nil {
		t.Fatal("built-in admin must not be deletable")
	}
	if err := st.Delete("viewer1"); err != nil {
		t.Fatal(err)
	}
	// New store (e.g. after restart) must load users instead of bootstrapping.
	st2, err := OpenStore(dir)
	if err != nil || len(st2.List()) != 1 {
		t.Fatalf("reload: %v, users=%d", err, len(st2.List()))
	}
	_ = filepath.Join(dir, "users.json")
}
