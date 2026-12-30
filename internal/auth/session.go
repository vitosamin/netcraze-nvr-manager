package auth

import (
	"crypto/sha256"
	"encoding/base64"
	"sync"
	"time"
)

type Session struct {
	Username  string
	CSRFToken string
	ExpiresAt time.Time
}

type sessionEntry struct {
	Session
	tokenHash [32]byte
}

// Sessions stores only SHA-256 hashes of opaque cookies in memory. Restarting
// the service logs everyone out.
type Sessions struct {
	mu       sync.Mutex
	ttl      time.Duration
	sessions map[[32]byte]*sessionEntry
}

func NewSessions(ttl time.Duration) *Sessions {
	if ttl <= 0 {
		ttl = 12 * time.Hour
	}
	return &Sessions{ttl: ttl, sessions: map[[32]byte]*sessionEntry{}}
}

func tokenHash(token string) [32]byte { return sha256.Sum256([]byte(token)) }

func base64RawURL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (s *Sessions) Create(username string) (token string, sess Session, err error) {
	token, err = randomToken(32)
	if err != nil {
		return "", Session{}, err
	}
	csrf, err := randomToken(24)
	if err != nil {
		return "", Session{}, err
	}
	sess = Session{Username: username, CSRFToken: csrf, ExpiresAt: time.Now().Add(s.ttl)}
	entry := &sessionEntry{Session: sess, tokenHash: tokenHash(token)}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(time.Now())
	s.sessions[entry.tokenHash] = entry
	return token, sess, nil
}

// Get returns a copy of the session for the given cookie token.
func (s *Sessions) Get(token string) (Session, bool) {
	h := tokenHash(token)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.sessions[h]
	if !ok {
		return Session{}, false
	}
	if now.After(e.ExpiresAt) {
		delete(s.sessions, h)
		return Session{}, false
	}
	return e.Session, true
}

func (s *Sessions) Delete(token string) {
	h := tokenHash(token)
	s.mu.Lock()
	delete(s.sessions, h)
	s.mu.Unlock()
}

func (s *Sessions) DeleteUser(username string, exceptToken string) {
	except := [32]byte{}
	if exceptToken != "" {
		except = tokenHash(exceptToken)
	}
	s.mu.Lock()
	for h, e := range s.sessions {
		if e.Username == username && h != except {
			delete(s.sessions, h)
		}
	}
	s.mu.Unlock()
}

func (s *Sessions) DeleteAll() {
	s.mu.Lock()
	s.sessions = map[[32]byte]*sessionEntry{}
	s.mu.Unlock()
}

func (s *Sessions) pruneLocked(now time.Time) {
	for h, e := range s.sessions {
		if now.After(e.ExpiresAt) {
			delete(s.sessions, h)
		}
	}
}
