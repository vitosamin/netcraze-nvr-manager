// Package events stores motion and other camera events. A JSONL file per day
// is append-only, so a power loss cannot corrupt the whole history; an
// incomplete trailing line is simply ignored on reload.
package events

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	TypeMotion  = "motion"
	SourceONVIF = "onvif"
)

type Event struct {
	ID       string    `json:"id"`
	CameraID string    `json:"camera_id"`
	Type     string    `json:"type"`
	Source   string    `json:"source"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end,omitempty"`
	Metadata string    `json:"metadata,omitempty"`
}

func (e Event) Active() bool { return e.End.IsZero() }

func (e Event) EffectiveEnd(now time.Time) time.Time {
	if e.End.IsZero() {
		return now
	}
	return e.End
}

type Store struct {
	dir string

	mu      sync.RWMutex
	byID    map[string]*Event
	active  map[string]string // cameraID -> event ID
	ordered []*Event
}

func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, byID: map[string]*Event{}, active: map[string]string{}}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	root := filepath.Join(s.dir, "events")
	_ = os.MkdirAll(root, 0o700)
	var files []string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".jsonl") {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 4096), 256*1024)
		for sc.Scan() {
			var e Event
			if err := json.Unmarshal(sc.Bytes(), &e); err != nil || e.ID == "" || e.CameraID == "" {
				continue
			}
			cur, ok := s.byID[e.ID]
			if !ok {
				cp := e
				s.byID[e.ID] = &cp
				continue
			}
			if !e.End.IsZero() {
				cur.End = e.End
			}
			if e.Start.Before(cur.Start) {
				cur.Start = e.Start
			}
		}
		_ = f.Close()
	}
	now := time.Now()
	for _, e := range s.byID {
		if e.End.IsZero() {
			// The process died while motion was active. Close the event after
			// a conservative tail instead of keeping a segment forever.
			e.End = e.Start.Add(60 * time.Second)
			if e.End.After(now) {
				e.End = now
			}
		}
	}
	s.rebuildLocked()
	return nil
}

func (s *Store) rebuildLocked() {
	s.ordered = s.ordered[:0]
	for _, e := range s.byID {
		s.ordered = append(s.ordered, e)
	}
	sort.Slice(s.ordered, func(i, j int) bool {
		if s.ordered[i].Start.Equal(s.ordered[j].Start) {
			return s.ordered[i].ID < s.ordered[j].ID
		}
		return s.ordered[i].Start.Before(s.ordered[j].Start)
	})
}

func newID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "evt_" + time.Now().UTC().Format("20060102150405.000000000")
	}
	return "evt_" + hex.EncodeToString(b)
}

func (s *Store) appendLocked(e Event) error {
	day := e.Start.UTC()
	if !e.End.IsZero() {
		// Close records are written to the day of the close time, so an event
		// spanning midnight still reloads correctly.
		day = e.End.UTC()
	}
	dir := filepath.Join(s.dir, "events", day.Format("2006-01"), day.Format("2006-01-02")+".jsonl")
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(dir, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(line, '\n'))
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}

// SetMotion opens or closes a motion event for a camera. Repeated "true"
// notifications do not create duplicate events.
func (s *Store) SetMotion(cameraID string, active bool, source string, at time.Time) (Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if active {
		if id, ok := s.active[cameraID]; ok {
			if e, ok := s.byID[id]; ok {
				return *e, nil
			}
		}
		if source == "" {
			source = SourceONVIF
		}
		e := &Event{ID: newID(), CameraID: cameraID, Type: TypeMotion, Source: source, Start: at}
		if err := s.appendLocked(*e); err != nil {
			return Event{}, err
		}
		s.byID[e.ID] = e
		s.active[cameraID] = e.ID
		s.rebuildLocked()
		return *e, nil
	}
	id, ok := s.active[cameraID]
	if !ok {
		return Event{}, nil
	}
	e, ok := s.byID[id]
	if !ok {
		delete(s.active, cameraID)
		return Event{}, nil
	}
	if at.Before(e.Start) {
		at = e.Start
	}
	e.End = at
	delete(s.active, cameraID)
	cp := *e
	if err := s.appendLocked(cp); err != nil {
		e.End = time.Time{}
		s.active[cameraID] = id
		return Event{}, err
	}
	return cp, nil
}

// CloseStale closes motion events that were active for too long, e.g. because
// the camera stopped sending the "false" notification.
func (s *Store) CloseStale(now time.Time, maxAge time.Duration) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	closed := 0
	for cam, id := range s.active {
		e, ok := s.byID[id]
		if !ok {
			delete(s.active, cam)
			continue
		}
		if now.Sub(e.Start) < maxAge {
			continue
		}
		e.End = now
		cp := *e
		if err := s.appendLocked(cp); err != nil {
			continue
		}
		delete(s.active, cam)
		closed++
	}
	return closed
}

type Filter struct {
	CameraID string
	Type     string
	From     time.Time
	To       time.Time
	Limit    int
}

func (s *Store) Query(f Filter) []Event {
	now := time.Now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Event, 0, 64)
	for i := len(s.ordered) - 1; i >= 0; i-- {
		e := s.ordered[i]
		if f.CameraID != "" && e.CameraID != f.CameraID {
			continue
		}
		if f.Type != "" && e.Type != f.Type {
			continue
		}
		end := e.EffectiveEnd(now)
		if !f.To.IsZero() && e.Start.After(f.To) {
			continue
		}
		if !f.From.IsZero() && end.Before(f.From) {
			continue
		}
		out = append(out, *e)
		if f.Limit > 0 && len(out) >= f.Limit {
			break
		}
	}
	return out
}

func (s *Store) Active(cameraID string) (Event, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.active[cameraID]
	if !ok {
		return Event{}, false
	}
	e, ok := s.byID[id]
	if !ok {
		return Event{}, false
	}
	return *e, true
}

// HasMotion reports whether [from,to] (extended by pre and post roll) overlaps
// at least one motion event of the camera. Archive retention uses it to keep
// event clips in motion mode.
func (s *Store) HasMotion(cameraID string, from, to time.Time, pre, post time.Duration) bool {
	// Keep a segment that overlaps the motion event extended by pre-roll
	// before the event and post-roll after it:
	//   [event.Start - pre, event.End + post] intersects [from, to]
	// <=> event.Start < to + pre and event.End > from - post.
	from = from.Add(-post)
	to = to.Add(pre)
	now := time.Now()
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := len(s.ordered) - 1; i >= 0; i-- {
		e := s.ordered[i]
		if e.CameraID != cameraID {
			continue
		}
		end := e.EffectiveEnd(now)
		if e.Start.Before(to) && end.After(from) {
			return true
		}
	}
	return false
}

// Cleanup removes event files older than cutoff and forgets their events.
func (s *Store) Cleanup(cutoff time.Time) (int, error) {
	root := filepath.Join(s.dir, "events")
	var removed int
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		dayStr := strings.TrimSuffix(d.Name(), ".jsonl")
		day, err := time.ParseInLocation("2006-01-02", dayStr, time.UTC)
		if err != nil {
			return nil
		}
		if day.Before(cutoff.UTC().Truncate(24 * time.Hour)) {
			if err := os.Remove(path); err == nil {
				removed++
			}
		}
		return nil
	})
	if err != nil {
		return removed, err
	}
	// Remove empty month directories.
	months, _ := os.ReadDir(root)
	for _, m := range months {
		if m.IsDir() {
			entries, _ := os.ReadDir(filepath.Join(root, m.Name()))
			if len(entries) == 0 {
				_ = os.Remove(filepath.Join(root, m.Name()))
			}
		}
	}
	s.mu.Lock()
	for id, e := range s.byID {
		if e.Start.Before(cutoff) && (e.End.IsZero() || e.End.Before(cutoff)) {
			delete(s.byID, id)
			delete(s.active, e.CameraID)
		}
	}
	s.rebuildLocked()
	s.mu.Unlock()
	return removed, nil
}

func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.byID)
}

var ErrInvalidEvent = errors.New("некорректное событие")
