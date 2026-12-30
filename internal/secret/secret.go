// Package secret implements at-rest encryption for camera credentials and
// passphrase-protected configuration backups.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/vitosamin/netcraze-nvr-manager/internal/fsutil"
)

const (
	KeySize       = 32
	nonceSize     = 12
	SealMagic     = "NVRSEAL1"
	BackupFormat  = "netcraze-nvr-backup"
	BackupVersion = 1
)

var (
	ErrWrongPassphrase = errors.New("неверная парольная фраза или повреждённая резервная копия")
	ErrCorrupt         = errors.New("повреждённые зашифрованные данные")
)

// Sealer encrypts small blobs with AES-256-GCM using a random nonce.
type Sealer struct {
	aead cipher.AEAD
	key  []byte
}

func LoadOrCreateKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if err == nil {
		if len(key) != KeySize {
			return nil, fmt.Errorf("master key %s: ожидается %d байт, получено %d", path, KeySize, len(key))
		}
		_ = os.Chmod(path, 0o600)
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key = make([]byte, KeySize)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, err
	}
	if err := fsutil.WriteFileAtomic(path, key, 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

func New(key []byte) (*Sealer, error) {
	if len(key) != KeySize {
		return nil, fmt.Errorf("master key: ожидается %d байт", KeySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead, key: append([]byte(nil), key...)}, nil
}

// Seal returns: magic (8 bytes) || nonce (12) || ciphertext+tag.
func (s *Sealer) Seal(plaintext []byte) ([]byte, error) {
	nonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	out := make([]byte, 0, len(SealMagic)+nonceSize+len(plaintext)+16)
	out = append(out, SealMagic...)
	out = append(out, nonce...)
	out = s.aead.Seal(out, nonce, plaintext, []byte(SealMagic))
	return out, nil
}

func (s *Sealer) Open(blob []byte) ([]byte, error) {
	header := len(SealMagic) + nonceSize
	if len(blob) < header+16 || string(blob[:len(SealMagic)]) != SealMagic {
		return nil, ErrCorrupt
	}
	nonce := blob[len(SealMagic):header]
	plain, err := s.aead.Open(nil, nonce, blob[header:], []byte(SealMagic))
	if err != nil {
		return nil, ErrCorrupt
	}
	return plain, nil
}

// BackupEnvelope is an encrypted configuration backup. The inner plaintext is
// JSON; it never reaches disk unencrypted.
type BackupEnvelope struct {
	Format     string `json:"format"`
	Version    int    `json:"version"`
	KDF        string `json:"kdf"`
	Iterations int    `json:"iterations"`
	Salt       string `json:"salt"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

// BackupIterations is high enough for an offline backup; it is used only when
// an administrator explicitly exports or restores configuration.
const BackupIterations = 320000

func SealBackup(passphrase string, plaintext []byte, iterations int) ([]byte, error) {
	if len(passphrase) < 8 {
		return nil, errors.New("парольная фраза резервной копии должна быть не короче 8 символов")
	}
	if iterations <= 0 {
		iterations = BackupIterations
	}
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, iterations, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	ct := aead.Seal(nil, nonce, plaintext, []byte(BackupFormat))
	env := BackupEnvelope{
		Format:     BackupFormat,
		Version:    BackupVersion,
		KDF:        "pbkdf2-sha256",
		Iterations: iterations,
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Nonce:      base64.StdEncoding.EncodeToString(nonce),
		Ciphertext: base64.StdEncoding.EncodeToString(ct),
	}
	return json.MarshalIndent(env, "", "  ")
}

func OpenBackup(passphrase string, blob []byte) ([]byte, error) {
	var env BackupEnvelope
	if err := json.Unmarshal(blob, &env); err != nil {
		return nil, ErrWrongPassphrase
	}
	if env.Format != BackupFormat || env.Version != BackupVersion || env.KDF != "pbkdf2-sha256" ||
		env.Iterations < 100000 || env.Iterations > 5000000 {
		return nil, ErrWrongPassphrase
	}
	salt, err := base64.StdEncoding.DecodeString(env.Salt)
	if err != nil || len(salt) < 8 {
		return nil, ErrWrongPassphrase
	}
	nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
	if err != nil || len(nonce) != nonceSize {
		return nil, ErrWrongPassphrase
	}
	ct, err := base64.StdEncoding.DecodeString(env.Ciphertext)
	if err != nil || len(ct) < 16 {
		return nil, ErrWrongPassphrase
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, env.Iterations, 32)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	plain, err := aead.Open(nil, nonce, ct, []byte(BackupFormat))
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	return plain, nil
}
