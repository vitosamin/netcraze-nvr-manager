// Package logx provides a bounded in-memory log ring and a rotating text log
// with defensive secret redaction.
package logx

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/fsutil"
)

const (
	maxRing       = 500
	maxLogBytes   = 2 << 20
	maxLineLength = 2000
)

var rtspSecret = regexp.MustCompile(`(?i)\b(rtsps?)://([^/\s:@]+):([^@\s/]+)@`)
var querySecret = regexp.MustCompile(`(?i)([?&](?:password|passwd|pass|pwd|token|key|secret|auth)=)([^&\s]+)`)
var bearerSecret = regexp.MustCompile(`(?i)(authorization:\s*(?:bearer|basic)\s+)(\S+)`)
var passwordLiteral = regexp.MustCompile(`(?i)((?:password|passwd|pass|pwd|token|secret)[\s"']*[:=][\s"']*)([^\s"',}]+)`)

type Entry struct {
	Time    time.Time `json:"time"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}

type Logger struct {
	mu   sync.Mutex
	ring []Entry
	path string
	file *os.File
	size int64
}

func New(stateDir string) (*Logger, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(stateDir, "app.log")
	l := &Logger{path: path}
	l.loadTail()
	if err := l.openLocked(); err != nil {
		return nil, err
	}
	return l, nil
}

func (l *Logger) loadTail() {
	f, err := os.Open(l.path)
	if err != nil {
		return
	}
	defer f.Close()
	// Rotation files are rare; a simple scanner is enough for a log capped at
	// 2 MiB.
	var lines []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), 64*1024)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	if len(lines) > maxRing {
		lines = lines[len(lines)-maxRing:]
	}
	for _, line := range lines {
		parts := strings.SplitN(line, " ", 3)
		if len(parts) != 3 {
			continue
		}
		t, err := time.Parse(time.RFC3339, parts[0])
		if err != nil {
			continue
		}
		l.ring = append(l.ring, Entry{Time: t, Level: parts[1], Message: Redact(parts[2])})
	}
}

func (l *Logger) openLocked() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	l.file, l.size = f, info.Size()
	return nil
}

func (l *Logger) rotateLocked() {
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	_ = os.Remove(l.path + ".1")
	_ = os.Rename(l.path, l.path+".1")
	_ = l.openLocked()
}

func (l *Logger) log(level, format string, args ...any) {
	msg := Redact(fmt.Sprintf(format, args...))
	if len(msg) > maxLineLength {
		msg = msg[:maxLineLength] + "..."
	}
	e := Entry{Time: time.Now(), Level: level, Message: msg}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ring = append(l.ring, e)
	if len(l.ring) > maxRing {
		l.ring = append([]Entry(nil), l.ring[len(l.ring)-maxRing:]...)
	}
	if l.file == nil {
		return
	}
	line := fmt.Sprintf("%s %s %s\n", e.Time.Format(time.RFC3339), level, msg)
	if l.size+int64(len(line)) > maxLogBytes {
		l.rotateLocked()
	}
	if l.file != nil {
		n, err := l.file.WriteString(line)
		if err == nil {
			l.size += int64(n)
		}
	}
}

func (l *Logger) Info(format string, args ...any)  { l.log("INFO", format, args...) }
func (l *Logger) Warn(format string, args ...any)  { l.log("WARN", format, args...) }
func (l *Logger) Error(format string, args ...any) { l.log("ERROR", format, args...) }

func (l *Logger) Entries(minLevel string, limit int) []Entry {
	if limit <= 0 || limit > maxRing {
		limit = 200
	}
	rank := map[string]int{"DEBUG": 0, "INFO": 1, "WARN": 2, "ERROR": 3}
	want, ok := rank[strings.ToUpper(minLevel)]
	if !ok {
		want = 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Entry, 0, limit)
	start := len(l.ring) - limit
	if start < 0 {
		start = 0
	}
	for _, e := range l.ring[start:] {
		if rank[e.Level] >= want {
			out = append(out, e)
		}
	}
	return out
}

func (l *Logger) InfoJSON(v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	l.Info("%s", b)
}

func (l *Logger) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
}

// Redact removes common password/token forms from a log message and from
// errors that are shown in the UI.
func Redact(s string) string {
	s = rtspSecret.ReplaceAllString(s, `$1://$2:***@`)
	s = querySecret.ReplaceAllString(s, `${1}***`)
	s = bearerSecret.ReplaceAllString(s, `${1}***`)
	s = passwordLiteral.ReplaceAllString(s, `${1}***`)
	return s
}

func WriteTestLog(path string, entries []Entry) error {
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "%s %s %s\n", e.Time.Format(time.RFC3339), e.Level, Redact(e.Message))
	}
	return fsutil.WriteFileAtomic(path, []byte(b.String()), 0o600)
}
