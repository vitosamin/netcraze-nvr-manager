package auth

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
	"github.com/vitosamin/netcraze-nvr-manager/internal/fsutil"
)

var usernamePattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{2,31}$`)

type User struct {
	Username           string    `json:"username"`
	Role               string    `json:"role"`
	PasswordHash       string    `json:"password_hash"`
	MustChangePassword bool      `json:"must_change_password,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

func (u User) Public() PublicUser {
	return PublicUser{
		Username:           u.Username,
		Role:               u.Role,
		MustChangePassword: u.MustChangePassword,
		CreatedAt:          u.CreatedAt,
		UpdatedAt:          u.UpdatedAt,
	}
}

type PublicUser struct {
	Username           string    `json:"username"`
	Role               string    `json:"role"`
	MustChangePassword bool      `json:"must_change_password,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// Store keeps users in users.json. Password hashes are salted PBKDF2; the
// plaintext password exists only during setup/reset and is never logged.
type Store struct {
	dir       string
	usersPath string
	initial   string

	mu    sync.RWMutex
	users []User
}

func OpenStore(configDir string) (*Store, error) {
	s := &Store{
		dir:       configDir,
		usersPath: filepath.Join(configDir, "users.json"),
		initial:   filepath.Join(configDir, "initial-admin-password"),
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	data, err := os.ReadFile(s.usersPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var users []User
	if err := json.Unmarshal(data, &users); err != nil {
		return fmt.Errorf("users.json: %w", err)
	}
	if err := validateUsers(users); err != nil {
		return err
	}
	s.users = users
	return nil
}

func validateUsers(users []User) error {
	if len(users) == 0 {
		return errors.New("список пользователей пуст")
	}
	seen := map[string]bool{}
	admins := 0
	for _, u := range users {
		if !usernamePattern.MatchString(u.Username) {
			return fmt.Errorf("некорректное имя пользователя %q", u.Username)
		}
		if seen[u.Username] {
			return fmt.Errorf("пользователь %q указан дважды", u.Username)
		}
		seen[u.Username] = true
		if u.Role != config.RoleAdmin && u.Role != config.RoleViewer {
			return fmt.Errorf("некорректная роль пользователя %s", u.Username)
		}
		if u.Role == config.RoleAdmin {
			admins++
		}
		if !strings.HasPrefix(u.PasswordHash, "pbkdf2-sha256$") {
			return fmt.Errorf("некорректный хеш пароля пользователя %s", u.Username)
		}
	}
	if admins == 0 {
		return errors.New("нужен хотя бы один администратор")
	}
	return nil
}

// ValidateUsers is exported for backup import and tests.
func ValidateUsers(users []User) error { return validateUsers(users) }

// Bootstrap creates the first administrator and writes a one-time password to
// a file readable only by root. The plaintext is never written to the log.
func (s *Store) Bootstrap() (created bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.users) > 0 {
		return false, nil
	}
	password, err := GeneratePassword()
	if err != nil {
		return false, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return false, err
	}
	now := time.Now()
	s.users = []User{{
		Username:           "admin",
		Role:               config.RoleAdmin,
		PasswordHash:       hash,
		MustChangePassword: true,
		CreatedAt:          now,
		UpdatedAt:          now,
	}}
	if err := s.writeLocked(); err != nil {
		s.users = nil
		return false, err
	}
	if err := fsutil.WriteFileAtomic(s.initial, []byte(password+"\n"), 0o600); err != nil {
		return false, err
	}
	return true, nil
}

// ResetAdmin generates a new one-time password for the built-in admin account
// and writes it to initial-admin-password. Used by the installer and by the
// "reset-admin" CLI command when the password is lost.
func (s *Store) ResetAdmin() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	password, err := GeneratePassword()
	if err != nil {
		return "", err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return "", err
	}
	now := time.Now()
	found := false
	for i := range s.users {
		if s.users[i].Username == "admin" {
			s.users[i].PasswordHash = hash
			s.users[i].MustChangePassword = true
			s.users[i].Role = config.RoleAdmin
			s.users[i].UpdatedAt = now
			found = true
		}
	}
	if !found {
		s.users = append(s.users, User{
			Username: "admin", Role: config.RoleAdmin, PasswordHash: hash,
			MustChangePassword: true, CreatedAt: now, UpdatedAt: now,
		})
	}
	if err := s.writeLocked(); err != nil {
		return "", err
	}
	if err := fsutil.WriteFileAtomic(s.initial, []byte(password+"\n"), 0o600); err != nil {
		return "", err
	}
	return s.initial, nil
}

func (s *Store) InitialPasswordPath() string {
	if _, err := os.Stat(s.initial); err != nil {
		return ""
	}
	return s.initial
}

func (s *Store) writeLocked() error {
	data, err := json.MarshalIndent(s.users, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fsutil.WriteFileKeepBackup(s.usersPath, data, 0o600)
}

func (s *Store) List() []PublicUser {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]PublicUser, len(s.users))
	for i := range s.users {
		out[i] = s.users[i].Public()
	}
	return out
}

// Raw returns a copy of users including hashes. It is used only for encrypted
// configuration backups.
func (s *Store) Raw() []User {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]User(nil), s.users...)
}

func (s *Store) Get(username string) (User, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, u := range s.users {
		if u.Username == username {
			return u, true
		}
	}
	return User{}, false
}

// Authenticate verifies credentials. It deliberately runs PBKDF2 even for an
// unknown user (see VerifyPassword).
func (s *Store) Authenticate(username, password string) (User, error) {
	u, ok := s.Get(username)
	hash := ""
	if ok {
		hash = u.PasswordHash
	}
	if !VerifyPassword(hash, password) || !ok {
		return User{}, ErrInvalidCredentials
	}
	return u, nil
}

func (s *Store) Create(username, password, role string) (PublicUser, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if !usernamePattern.MatchString(username) {
		return PublicUser{}, errors.New("имя пользователя: 3..32 символа, латиница в нижнем регистре, цифры, точка, дефис, подчёркивание; начинается с буквы")
	}
	if role != config.RoleAdmin && role != config.RoleViewer {
		return PublicUser{}, errors.New("роль: admin или viewer")
	}
	hash, err := HashPassword(password)
	if err != nil {
		return PublicUser{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.users {
		if u.Username == username {
			return PublicUser{}, errors.New("пользователь уже существует")
		}
	}
	now := time.Now()
	u := User{Username: username, Role: role, PasswordHash: hash, MustChangePassword: true, CreatedAt: now, UpdatedAt: now}
	old := s.users
	s.users = append(append([]User(nil), s.users...), u)
	if err := s.writeLocked(); err != nil {
		s.users = old
		return PublicUser{}, err
	}
	return u.Public(), nil
}

// SetPassword changes a password. mustChange forces a change at next login.
func (s *Store) SetPassword(username, password string, mustChange bool) error {
	hash, err := HashPassword(password)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.users {
		if s.users[i].Username == username {
			old := s.users[i]
			s.users[i].PasswordHash = hash
			s.users[i].MustChangePassword = mustChange
			s.users[i].UpdatedAt = time.Now()
			if err := s.writeLocked(); err != nil {
				s.users[i] = old
				return err
			}
			if username == "admin" {
				_ = os.Remove(s.initial)
			}
			return nil
		}
	}
	return errors.New("пользователь не найден")
}

func (s *Store) Delete(username string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if username == "admin" {
		return errors.New("встроенного администратора admin удалить нельзя")
	}
	idx := -1
	for i := range s.users {
		if s.users[i].Username == username {
			idx = i
		}
	}
	if idx < 0 {
		return errors.New("пользователь не найден")
	}
	next := append([]User(nil), s.users[:idx]...)
	next = append(next, s.users[idx+1:]...)
	if err := validateUsers(next); err != nil {
		return errors.New("нельзя удалить последнего администратора")
	}
	old := s.users
	s.users = next
	if err := s.writeLocked(); err != nil {
		s.users = old
		return err
	}
	return nil
}

// ReplaceAll replaces users from a backup. The caller must restart the service.
func (s *Store) ReplaceAll(users []User) error {
	if err := validateUsers(users); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.users
	s.users = append([]User(nil), users...)
	if err := s.writeLocked(); err != nil {
		s.users = old
		return err
	}
	_ = os.Remove(s.initial)
	return nil
}

// StageReplace writes users for the next start without changing the running
// process. Used by backup restore.
func (s *Store) StageReplace(users []User) error {
	if err := validateUsers(users); err != nil {
		return err
	}
	data, err := json.MarshalIndent(users, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	s.mu.Lock()
	defer s.mu.Unlock()
	old, _ := os.ReadFile(s.usersPath)
	if err := fsutil.WriteFileKeepBackup(s.usersPath, data, 0o600); err != nil {
		if old != nil {
			_ = fsutil.WriteFileAtomic(s.usersPath, old, 0o600)
		}
		return err
	}
	_ = os.Remove(s.initial)
	return nil
}

// NewSessionID is shared by the session store.
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64RawURL(b), nil
}
