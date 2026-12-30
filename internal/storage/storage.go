// Package storage validates and monitors the external archive filesystem.
// The NVR never falls back to the router's internal storage: if the configured
// external mount disappears, recorders are stopped.
package storage

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	MarkerName         = ".netcraze-nvr-storage"
	MountInfoPath      = "/proc/mounts"
	archiveDirName     = "archive"
	exportsDirName     = "exports"
	checkCacheDuration = 3 * time.Second
)

var (
	ErrNotConfigured = errors.New("хранилище не настроено")
	ErrNotReady      = errors.New("внешнее хранилище недоступно")
	ErrLowSpace      = errors.New("недостаточно свободного места на внешнем хранилище")
)

var allowedFSTypes = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true,
	"f2fs": true, "vfat": true, "msdos": true, "exfat": true, "ntfs": true,
	"ntfs3": true, "fuseblk": true, "nfs": true, "nfs4": true, "cifs": true,
	"smb3": true, "zfs": true, "jfs": true, "ufs": true,
}

// These mountpoints belong to the router OS. USB drives mounted below
// /tmp/mnt/... are still allowed because the check runs on the mountpoint, not
// on its path prefix.
var blockedMountpoints = []string{
	"/", "/storage", "/overlay", "/var", "/etc", "/usr", "/bin", "/sbin",
	"/lib", "/boot", "/rom", "/root", "/proc", "/sys", "/dev", "/run",
}

type Mount struct {
	Device     string
	Mountpoint string
	FSType     string
}

type Options struct {
	Root           string
	MinFreeBytes   int64
	MaxBytes       int64
	SkipValidation bool // used only by tests and development fixtures
}

type Status struct {
	Configured  bool      `json:"configured"`
	Valid       bool      `json:"valid"`
	LowSpace    bool      `json:"low_space"`
	Root        string    `json:"root"`
	Mountpoint  string    `json:"mountpoint,omitempty"`
	Device      string    `json:"device,omitempty"`
	FSType      string    `json:"fstype,omitempty"`
	TotalBytes  int64     `json:"total_bytes"`
	FreeBytes   int64     `json:"free_bytes"`
	UsableBytes int64     `json:"usable_bytes"`
	ArchiveUsed int64     `json:"archive_used"`
	MinFree     int64     `json:"min_free_bytes"`
	MaxBytes    int64     `json:"max_bytes"`
	Message     string    `json:"message"`
	CheckedAt   time.Time `json:"checked_at"`
}

type Candidate struct {
	Mountpoint  string `json:"mountpoint"`
	Device      string `json:"device"`
	FSType      string `json:"fstype"`
	TotalBytes  int64  `json:"total_bytes"`
	FreeBytes   int64  `json:"free_bytes"`
	Initialized bool   `json:"initialized"`
	Selected    bool   `json:"selected"`
}

// Manager holds the configured storage options and a short-lived health cache.
type Manager struct {
	mu       sync.Mutex
	opts     Options
	status   Status
	hasStat  bool
	cacheAt  time.Time
	revision uint64
}

func New(opts Options) *Manager {
	return &Manager{opts: opts}
}

func (m *Manager) Configure(opts Options) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts != opts {
		m.revision++
	}
	m.opts = opts
	m.hasStat = false
}

func (m *Manager) Options() Options {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.opts
}

func (m *Manager) Revision() uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.revision
}

func (m *Manager) ArchiveRoot() string {
	m.mu.Lock()
	root := m.opts.Root
	m.mu.Unlock()
	if root == "" {
		return ""
	}
	return filepath.Join(root, archiveDirName)
}

func (m *Manager) ExportsRoot() string {
	m.mu.Lock()
	root := m.opts.Root
	m.mu.Unlock()
	if root == "" {
		return ""
	}
	return filepath.Join(root, exportsDirName)
}

func (m *Manager) marker() string {
	m.mu.Lock()
	root := m.opts.Root
	m.mu.Unlock()
	return filepath.Join(root, MarkerName)
}

// Check returns a cached validation result. force bypasses the 3 second cache.
func (m *Manager) Check(force bool) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !force && m.hasStat && time.Since(m.cacheAt) < checkCacheDuration {
		return m.status
	}
	st := m.checkLocked(true)
	m.status = st
	m.cacheAt = time.Now()
	m.hasStat = true
	return st
}

func (m *Manager) checkLocked(writeTest bool) Status {
	st := Status{
		Root:      m.opts.Root,
		MinFree:   m.opts.MinFreeBytes,
		MaxBytes:  m.opts.MaxBytes,
		CheckedAt: time.Now(),
	}
	if strings.TrimSpace(m.opts.Root) == "" {
		st.Message = "хранилище не настроено"
		return st
	}
	st.Configured = true
	root := filepath.Clean(m.opts.Root)
	if !filepath.IsAbs(root) {
		st.Message = "путь хранилища должен быть абсолютным"
		return st
	}
	if m.opts.SkipValidation {
		if err := os.MkdirAll(filepath.Join(root, archiveDirName), 0o700); err != nil {
			st.Message = "не удалось подготовить каталог архива: " + err.Error()
			return st
		}
		statfs, err := statFS(root)
		if err != nil {
			st.Message = "statfs: " + err.Error()
			return st
		}
		st.Valid = true
		st.TotalBytes = statfs.total
		st.FreeBytes = statfs.free
		st.UsableBytes = max64(0, statfs.free-m.opts.MinFreeBytes)
		st.LowSpace = statfs.free < m.opts.MinFreeBytes
		st.Message = "ok"
		return st
	}

	mount, err := findMount(root, MountInfoPath)
	if err != nil {
		st.Message = err.Error()
		return st
	}
	st.Mountpoint = mount.Mountpoint
	st.Device = mount.Device
	st.FSType = mount.FSType
	if err := validateMount(root, mount); err != nil {
		st.Message = err.Error()
		return st
	}
	markerInfo, err := os.Lstat(filepath.Join(root, MarkerName))
	if err != nil || !markerInfo.Mode().IsRegular() {
		st.Message = "на внешнем накопителе нет маркера " + MarkerName + " (хранилище не инициализировано)"
		return st
	}
	statfs, err := statFS(root)
	if err != nil {
		st.Message = "не удалось прочитать файловую систему: " + err.Error()
		return st
	}
	if statfs.total <= 0 {
		st.Message = "нулевой размер файловой системы"
		return st
	}
	st.Valid = true
	st.TotalBytes = statfs.total
	st.FreeBytes = statfs.free
	st.LowSpace = statfs.free < m.opts.MinFreeBytes
	st.UsableBytes = max64(0, statfs.free-m.opts.MinFreeBytes)
	if m.opts.MaxBytes > 0 {
		// Usable is further limited by the archive budget; archive usage is
		// added by the API layer, which knows the index size.
		st.UsableBytes = min64(st.UsableBytes, m.opts.MaxBytes)
	}
	if st.LowSpace {
		st.Message = "свободного места меньше резерва; запись остановлена"
	} else {
		st.Message = "ok"
	}
	if writeTest {
		if err := writeProbe(root); err != nil {
			st.Valid = false
			st.Message = "файловая система недоступна для записи: " + err.Error()
		}
	}
	return st
}

// fresh does a structural validation that bypasses the cache. It does not
// create any directory on the filesystem, because a missing mount would
// otherwise be silently recreated on the router's parent filesystem. Recorders
// call this before every attempt to create a segment directory.
func (m *Manager) fresh(writeTest bool) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.checkLocked(writeTest)
	m.status = st
	m.cacheAt = time.Now()
	m.hasStat = true
	return st
}

// Ready returns the validated root or an error. It is called by recorders
// before any file is created.
func (m *Manager) Ready() (string, error) {
	st := m.fresh(false)
	if !st.Configured {
		return "", ErrNotConfigured
	}
	if !st.Valid {
		return "", fmt.Errorf("%w: %s", ErrNotReady, st.Message)
	}
	if st.LowSpace {
		return "", ErrLowSpace
	}
	return filepath.Clean(st.Root), nil
}

func (m *Manager) PrepareDirs(cameraID string) (string, error) {
	root, err := m.Ready()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, archiveDirName, cameraID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

func (m *Manager) ArchiveSizeKnown(used int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.ArchiveUsed = used
}

// ReadMounts parses /proc/mounts. Octal escapes such as \040 are decoded.
func ReadMounts(path string) ([]Mount, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Mount
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		out = append(out, Mount{
			Device:     unescapeMount(fields[0]),
			Mountpoint: unescapeMount(fields[1]),
			FSType:     fields[2],
		})
	}
	return out, sc.Err()
}

func unescapeMount(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func findMount(root, mtab string) (Mount, error) {
	mounts, err := ReadMounts(mtab)
	if err != nil {
		return Mount{}, fmt.Errorf("не удалось прочитать таблицу монтирования: %w", err)
	}
	return SelectMount(root, mounts)
}

func SelectMount(root string, mounts []Mount) (Mount, error) {
	root = filepath.Clean(root)
	best := Mount{}
	found := false
	for _, m := range mounts {
		mp := filepath.Clean(m.Mountpoint)
		if root != mp && !strings.HasPrefix(root, mp+"/") {
			continue
		}
		if !found || len(mp) > len(filepath.Clean(best.Mountpoint)) {
			best, found = m, true
		}
	}
	if !found {
		return Mount{}, errors.New("точка монтирования для пути не найдена")
	}
	return best, nil
}

func validateMount(root string, m Mount) error {
	mp := filepath.Clean(m.Mountpoint)
	if !filepath.IsAbs(root) {
		return errors.New("путь хранилища должен быть абсолютным")
	}
	for _, b := range blockedMountpoints {
		if mp == b || (b != "/" && strings.HasPrefix(mp, b+"/")) {
			return fmt.Errorf("точка монтирования %s относится к системному хранилищу роутера", mp)
		}
	}
	if !allowedFSTypes[strings.ToLower(m.FSType)] {
		return fmt.Errorf("файловая система %s не подходит для архива; нужен внешний диск или сетевое хранилище", m.FSType)
	}
	return nil
}

func statFS(path string) (struct{ total, free int64 }, error) {
	var out struct{ total, free int64 }
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return out, err
	}
	out.total = int64(st.Blocks) * int64(st.Bsize)
	out.free = int64(st.Bavail) * int64(st.Bsize)
	return out, nil
}

func writeProbe(root string) error {
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	path := filepath.Join(root, ".nvr-write-"+hex.EncodeToString(suffix))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write([]byte{1})
	cerr := f.Close()
	_ = os.Remove(path)
	if werr != nil {
		return werr
	}
	return cerr
}

func freeReserve(o Options) int64 {
	if o.MaxBytes > 0 && o.MaxBytes < o.MinFreeBytes {
		return o.MaxBytes
	}
	return o.MinFreeBytes
}

// Candidates lists mounted external filesystems suitable for the archive.
// Unmounted directories are not offered.
func Candidates(selectedRoot string) ([]Candidate, error) {
	mounts, err := ReadMounts(MountInfoPath)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []Candidate
	for _, m := range mounts {
		mp := filepath.Clean(m.Mountpoint)
		if seen[mp] {
			continue
		}
		seen[mp] = true
		if validateMount(mp, m) != nil {
			continue
		}
		st, err := statFS(mp)
		if err != nil || st.total <= 0 {
			continue
		}
		_, markerErr := os.Stat(filepath.Join(mp, MarkerName))
		out = append(out, Candidate{
			Mountpoint:  mp,
			Device:      m.Device,
			FSType:      m.FSType,
			TotalBytes:  st.total,
			FreeBytes:   st.free,
			Initialized: markerErr == nil,
			Selected:    selectedRoot != "" && filepath.Clean(selectedRoot) == mp,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mountpoint < out[j].Mountpoint })
	return out, nil
}

// Initialize marks an external mount as an NVR archive. The caller must be an
// authenticated administrator; this is intentionally separate from Check.
func Initialize(root string) error {
	root = filepath.Clean(root)
	if !filepath.IsAbs(root) {
		return errors.New("путь хранилища должен быть абсолютным")
	}
	mount, err := findMount(root, MountInfoPath)
	if err != nil {
		return err
	}
	if err := validateMount(root, mount); err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return fmt.Errorf("не удалось создать каталог хранилища: %w", err)
	}
	if st, err := statFS(root); err != nil || st.total <= 0 {
		return errors.New("хранилище недоступно")
	}
	marker := filepath.Join(root, MarkerName)
	if info, err := os.Lstat(marker); err == nil && !info.Mode().IsRegular() {
		return errors.New("маркер хранилища имеет недопустимый тип")
	}
	if err := os.WriteFile(marker, []byte("netcraze-nvr-manager\n"), 0o600); err != nil {
		return fmt.Errorf("не удалось создать маркер хранилища: %w", err)
	}
	return nil
}

// ValidateMountForTest exposes pure mount validation to tests.
func ValidateMountForTest(root string, m Mount) error { return validateMount(root, m) }

func min64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
