// Package archive indexes fragmented MP4 segments. The filesystem is the
// source of truth: after a crash the index is rebuilt by scanning segment
// files, so no separate database can be lost.
package archive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/logx"
)

const segmentTimeLayout = "20060102-150405"

var cameraDirPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{2,47}$`)
var segmentFilePattern = regexp.MustCompile(`^\d{8}-\d{6}\.mp4$`)

var (
	ErrNotFound = errors.New("сегмент не найден")
	ErrOngoing  = errors.New("сегмент ещё записывается")
)

type Segment struct {
	ID       string    `json:"id"`
	CameraID string    `json:"camera_id"`
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Size     int64     `json:"size"`
	Ongoing  bool      `json:"ongoing"`

	fileName string
	filePath string
	modTime  time.Time
}

type cameraState struct {
	dir       string
	dirMtime  time.Time
	byName    map[string]*Segment
	sorted    []*Segment
	byID      map[string]*Segment
	totalSize int64
}

type Archive struct {
	mu             sync.RWMutex
	root           string
	exportsRoot    string
	segmentSeconds int
	rootMtime      time.Time
	rootKnown      bool
	cameras        map[string]*cameraState
	log            *logx.Logger
}

func New(log *logx.Logger) *Archive {
	return &Archive{log: log, cameras: map[string]*cameraState{}}
}

// SetRoot switches the archive root. Any change discards the in-memory index;
// the next Sync rebuilds it.
func (a *Archive) SetRoot(archiveRoot, exportsRoot string, segmentSeconds int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if segmentSeconds <= 0 {
		segmentSeconds = 60
	}
	if a.root == archiveRoot && a.exportsRoot == exportsRoot && a.segmentSeconds == segmentSeconds {
		return
	}
	a.root = archiveRoot
	a.exportsRoot = exportsRoot
	a.segmentSeconds = segmentSeconds
	a.cameras = map[string]*cameraState{}
	a.rootKnown = false
	a.rootMtime = time.Time{}
}

func (a *Archive) Root() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.root
}

func segmentID(camID, name string) string {
	h := sha256.Sum256([]byte(camID + "/" + name))
	return hex.EncodeToString(h[:16])
}

func (a *Archive) exportRoot() string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.exportsRoot
}

// Sync performs a full rebuild when full is true, otherwise it incrementally
// discovers new files by watching directory mtimes and refreshes the tail of
// the currently recording segment.
func (a *Archive) Sync(full bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.syncLocked(full)
}

func (a *Archive) syncLocked(full bool) error {
	root := a.root
	if root == "" {
		a.cameras = map[string]*cameraState{}
		a.rootKnown = false
		return nil
	}
	now := time.Now()
	rootInfo, err := os.Stat(root)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			a.cameras = map[string]*cameraState{}
			a.rootKnown = false
			return nil
		}
		return err
	}
	if !rootInfo.IsDir() {
		return fmt.Errorf("%s: не каталог", root)
	}
	if full || !a.rootKnown || !rootInfo.ModTime().Equal(a.rootMtime) {
		if err := a.rescanRootLocked(now); err != nil {
			return err
		}
		a.rootMtime = rootInfo.ModTime()
		a.rootKnown = true
	}
	for _, cs := range a.cameras {
		if err := a.refreshCameraLocked(cs, full, now); err != nil {
			if a.log != nil {
				a.log.Warn("архив: камера %s: %v", cs.dir, err)
			}
			continue
		}
	}
	return nil
}

func (a *Archive) rescanRootLocked(now time.Time) error {
	entries, err := os.ReadDir(a.root)
	if err != nil {
		return err
	}
	present := map[string]bool{}
	for _, e := range entries {
		if !e.IsDir() || !cameraDirPattern.MatchString(e.Name()) {
			continue
		}
		present[e.Name()] = true
		if _, ok := a.cameras[e.Name()]; !ok {
			a.cameras[e.Name()] = &cameraState{
				dir:    e.Name(),
				byName: map[string]*Segment{},
				byID:   map[string]*Segment{},
			}
		}
	}
	for id := range a.cameras {
		if !present[id] {
			delete(a.cameras, id)
		}
	}
	_ = now
	return nil
}

func (a *Archive) refreshCameraLocked(cs *cameraState, full bool, now time.Time) error {
	dirPath := filepath.Join(a.root, cs.dir)
	info, err := os.Stat(dirPath)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("не каталог")
	}
	if full || cs.dirMtime.IsZero() || !info.ModTime().Equal(cs.dirMtime) {
		entries, err := os.ReadDir(dirPath)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !segmentFilePattern.MatchString(name) {
				continue
			}
			seen[name] = true
			if _, ok := cs.byName[name]; ok {
				continue
			}
			start, err := time.ParseInLocation(segmentTimeLayout, strings.TrimSuffix(name, ".mp4"), time.UTC)
			if err != nil {
				continue
			}
			fi, err := e.Info()
			if err != nil || !fi.Mode().IsRegular() {
				continue
			}
			seg := &Segment{
				ID:       segmentID(cs.dir, name),
				CameraID: cs.dir,
				Start:    start,
				Size:     fi.Size(),
				fileName: name,
				filePath: filepath.Join(dirPath, name),
				modTime:  fi.ModTime().UTC(),
			}
			cs.byName[name] = seg
			cs.byID[seg.ID] = seg
		}
		for name, seg := range cs.byName {
			if !seen[name] {
				delete(cs.byName, name)
				delete(cs.byID, seg.ID)
			}
		}
		cs.dirMtime = info.ModTime()
	} else {
		// Same directory mtime: refresh the last file's size/mtime in place.
		if len(cs.sorted) > 0 {
			seg := cs.sorted[len(cs.sorted)-1]
			if fi, err := os.Stat(seg.filePath); err == nil {
				seg.Size = fi.Size()
				seg.modTime = fi.ModTime().UTC()
			}
		}
	}
	a.rebuildCameraLocked(cs, now)
	return nil
}

func (a *Archive) rebuildCameraLocked(cs *cameraState, now time.Time) {
	ordered := make([]*Segment, 0, len(cs.byName))
	var total int64
	for _, seg := range cs.byName {
		ordered = append(ordered, seg)
		total += seg.Size
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Start.Equal(ordered[j].Start) {
			return ordered[i].fileName < ordered[j].fileName
		}
		return ordered[i].Start.Before(ordered[j].Start)
	})
	threshold := now.Add(-time.Duration(a.segmentSeconds+15) * time.Second)
	lastIdx := len(ordered) - 1
	for i, seg := range ordered {
		seg.Ongoing = false
		if i < lastIdx {
			nextStart := ordered[i+1].Start
			end := nextStart
			if seg.modTime.After(seg.Start) && seg.modTime.Before(nextStart) {
				end = seg.modTime
			}
			seg.End = end
		} else {
			if seg.modTime.After(seg.Start) {
				seg.End = seg.modTime
			} else {
				seg.End = seg.Start
			}
			if seg.modTime.After(threshold) {
				seg.Ongoing = true
				if seg.End.Before(now) {
					seg.End = now
				}
			}
			if seg.End.Before(seg.Start) {
				seg.End = seg.Start
			}
		}
	}
	cs.sorted = ordered
	cs.totalSize = total
}

type Query struct {
	CameraID string
	From     time.Time
	To       time.Time
	Limit    int
}

func (a *Archive) Query(q Query) ([]Segment, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	now := time.Now()
	var cams []*cameraState
	if q.CameraID != "" {
		if cs, ok := a.cameras[q.CameraID]; ok {
			cams = append(cams, cs)
		}
	} else {
		for _, cs := range a.cameras {
			cams = append(cams, cs)
		}
	}
	var out []Segment
	truncated := false
	for _, cs := range cams {
		for _, seg := range cs.sorted {
			end := seg.End
			if seg.Ongoing && now.After(end) {
				end = now
			}
			if !q.From.IsZero() && !end.After(q.From) {
				continue
			}
			if !q.To.IsZero() && !seg.Start.Before(q.To) {
				continue
			}
			if q.Limit > 0 && len(out) >= q.Limit {
				truncated = true
				break
			}
			cp := *seg
			cp.End = end
			out = append(out, cp)
		}
		if truncated {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, truncated
}

func (a *Archive) Get(id string) (Segment, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, cs := range a.cameras {
		if seg, ok := cs.byID[id]; ok {
			cp := *seg
			return cp, nil
		}
	}
	return Segment{}, ErrNotFound
}

func (a *Archive) Open(seg Segment) (*os.File, os.FileInfo, error) {
	f, err := os.Open(seg.filePath)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, fi, nil
}

// PathForFFmpeg returns the internal path of an indexed segment. It is used
// only by server-side export/transcode handlers, never by API clients.
func (a *Archive) PathForFFmpeg(seg Segment) string { return seg.filePath }

type CameraStats struct {
	CameraID    string    `json:"camera_id"`
	Segments    int       `json:"segments"`
	Bytes       int64     `json:"bytes"`
	Oldest      time.Time `json:"oldest,omitempty"`
	Newest      time.Time `json:"newest,omitempty"`
	OldestStart time.Time `json:"oldest_start,omitempty"`
	NewestEnd   time.Time `json:"newest_end,omitempty"`
}

type Stats struct {
	Bytes     int64         `json:"bytes"`
	Segments  int           `json:"segments"`
	Oldest    time.Time     `json:"oldest,omitempty"`
	Newest    time.Time     `json:"newest,omitempty"`
	Cameras   []CameraStats `json:"cameras"`
	KnownCams []string      `json:"-"`
}

func (a *Archive) Stats() Stats {
	a.mu.RLock()
	defer a.mu.RUnlock()
	st := Stats{Cameras: make([]CameraStats, 0, len(a.cameras))}
	for id, cs := range a.cameras {
		csStats := CameraStats{CameraID: id, Segments: len(cs.sorted), Bytes: cs.totalSize}
		if len(cs.sorted) > 0 {
			first, last := cs.sorted[0], cs.sorted[len(cs.sorted)-1]
			csStats.OldestStart = first.Start
			csStats.NewestEnd = last.End
			csStats.Oldest = first.Start
			csStats.Newest = last.Start
			if st.Oldest.IsZero() || first.Start.Before(st.Oldest) {
				st.Oldest = first.Start
			}
			if last.Start.After(st.Newest) {
				st.Newest = last.Start
			}
		}
		st.Bytes += cs.totalSize
		st.Segments += len(cs.sorted)
		st.Cameras = append(st.Cameras, csStats)
		st.KnownCams = append(st.KnownCams, id)
	}
	sort.Slice(st.Cameras, func(i, j int) bool { return st.Cameras[i].CameraID < st.Cameras[j].CameraID })
	sort.Strings(st.KnownCams)
	return st
}

type Policy struct {
	RetentionDays int
	RecordMode    string
	MotionPreSec  int
	MotionPostSec int
}

type RetentionOptions struct {
	Now      time.Time
	Policies map[string]Policy
	Default  Policy
	Coverage interface {
		HasMotion(cameraID string, from, to time.Time, pre, post time.Duration) bool
	}
	MotionHold time.Duration
}

type RetentionResult struct {
	Deleted    int
	FreedBytes int64
	Errors     []string
}

// EnforceAge deletes segments beyond each camera's retention and, in motion
// mode, segments that do not overlap a motion event (after a short hold window
// so a late ONVIF notification can still protect its pre-roll).
func (a *Archive) EnforceAge(opts RetentionOptions) RetentionResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if opts.MotionHold <= 0 {
		opts.MotionHold = 2 * time.Duration(a.segmentSeconds) * time.Second
		if opts.MotionHold < 90*time.Second {
			opts.MotionHold = 90 * time.Second
		}
	}
	var res RetentionResult
	for _, cs := range a.cameras {
		pol, ok := opts.Policies[cs.dir]
		if !ok {
			pol = opts.Default
		}
		if pol.RetentionDays <= 0 {
			pol.RetentionDays = 7
		}
		cutoff := now.AddDate(0, 0, -pol.RetentionDays)
		for _, seg := range append([]*Segment(nil), cs.sorted...) {
			if seg.Ongoing {
				continue
			}
			remove := false
			if seg.End.Before(cutoff) {
				remove = true
			} else if pol.RecordMode == "motion" && seg.End.Before(now.Add(-opts.MotionHold)) {
				from := seg.Start
				to := seg.End
				pre := time.Duration(pol.MotionPreSec) * time.Second
				post := time.Duration(pol.MotionPostSec) * time.Second
				has := false
				if opts.Coverage != nil {
					has = opts.Coverage.HasMotion(cs.dir, from, to, pre, post)
				}
				if !has {
					remove = true
				}
			}
			if remove {
				freed, err := a.removeLocked(cs, seg)
				if err != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("%s/%s: %v", cs.dir, seg.fileName, err))
					continue
				}
				res.Deleted++
				res.FreedBytes += freed
			}
		}
		if len(cs.sorted) == 0 {
			_ = os.Remove(filepath.Join(a.root, cs.dir))
		}
		a.rebuildCameraLocked(cs, now)
	}
	return res
}

// EnforceBudget deletes the oldest deletable segments until the archive fits
// the explicit byte budget and the filesystem has at least minFree bytes free.
func (a *Archive) EnforceBudget(maxBytes, freeBytes, minFreeBytes int64) RetentionResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	var res RetentionResult
	need := int64(0)
	total := a.totalLocked()
	if maxBytes > 0 && total > maxBytes {
		need = total - maxBytes
	}
	if freeBytes >= 0 && freeBytes < minFreeBytes {
		if d := minFreeBytes - freeBytes; d > need {
			need = d
		}
	}
	if need <= 0 {
		return res
	}
	type candidate struct {
		cs  *cameraState
		seg *Segment
	}
	var all []candidate
	for _, cs := range a.cameras {
		for _, seg := range cs.sorted {
			if !seg.Ongoing {
				all = append(all, candidate{cs, seg})
			}
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].seg.Start.Before(all[j].seg.Start) })
	for _, c := range all {
		if res.FreedBytes >= need {
			break
		}
		freed, err := a.removeLocked(c.cs, c.seg)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s/%s: %v", c.cs.dir, c.seg.fileName, err))
			continue
		}
		res.Deleted++
		res.FreedBytes += freed
	}
	for _, cs := range a.cameras {
		if len(cs.sorted) > 0 {
			a.rebuildCameraLocked(cs, time.Now())
		}
	}
	return res
}

func (a *Archive) totalLocked() int64 {
	var total int64
	for _, cs := range a.cameras {
		total += cs.totalSize
	}
	return total
}

func (a *Archive) removeLocked(cs *cameraState, seg *Segment) (int64, error) {
	root := filepath.Clean(a.root)
	path := filepath.Clean(seg.filePath)
	if path == root || !strings.HasPrefix(path, root+string(os.PathSeparator)) {
		return 0, errors.New("попытка удалить файл вне хранилища")
	}
	if fi, err := os.Lstat(path); err == nil {
		if !fi.Mode().IsRegular() {
			return 0, errors.New("сегмент не является обычным файлом")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	size := seg.Size
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	delete(cs.byName, seg.fileName)
	delete(cs.byID, seg.ID)
	// Filter the sorted slice in place.
	next := cs.sorted[:0]
	for _, s := range cs.sorted {
		if s.ID != seg.ID {
			next = append(next, s)
		}
	}
	cs.sorted = next
	cs.totalSize -= size
	if cs.totalSize < 0 {
		cs.totalSize = 0
	}
	if len(cs.sorted) == 0 {
		delete(a.cameras, cs.dir)
		_ = os.Remove(filepath.Join(a.root, cs.dir))
	}
	return size, nil
}

// DeleteCamera removes all files of a camera. The caller must ensure storage
// is currently available and that the user explicitly requested file deletion.
func (a *Archive) DeleteCamera(cameraID string) error {
	if !cameraDirPattern.MatchString(cameraID) {
		return errors.New("некорректный id камеры")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.root == "" {
		return errors.New("хранилище не настроено")
	}
	dir := filepath.Join(a.root, cameraID)
	if filepath.Dir(filepath.Clean(dir)) != filepath.Clean(a.root) {
		return errors.New("путь вне архива")
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	delete(a.cameras, cameraID)
	_ = a.syncLocked(false)
	return nil
}

// ResolveForExport returns files for the selected segments ordered by start.
// Ongoing segments are rejected because their MP4 is incomplete.
func (a *Archive) ResolveForExport(ids []string) ([]Segment, error) {
	if len(ids) == 0 {
		return nil, errors.New("не выбраны фрагменты")
	}
	seen := map[string]bool{}
	var out []Segment
	a.mu.RLock()
	defer a.mu.RUnlock()
	index := map[string]*Segment{}
	for _, cs := range a.cameras {
		for id, seg := range cs.byID {
			index[id] = seg
		}
	}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		seen[id] = true
		seg, ok := index[id]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		if seg.Ongoing {
			return nil, ErrOngoing
		}
		out = append(out, *seg)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out, nil
}

// ExportConcat writes a stream-copy concatenation of the segments to w.
func (a *Archive) ExportConcat(ctx context.Context, ffmpeg string, segs []Segment, w io.Writer) error {
	if len(segs) == 0 {
		return errors.New("не выбраны фрагменты")
	}
	exports := a.exportRoot()
	if exports == "" {
		return errors.New("каталог экспорта не настроен")
	}
	if err := os.MkdirAll(exports, 0o700); err != nil {
		return err
	}
	list, err := os.CreateTemp(exports, "export-*.txt")
	if err != nil {
		return err
	}
	listName := list.Name()
	defer os.Remove(listName)
	bw := &strings.Builder{}
	for _, seg := range segs {
		fmt.Fprintf(bw, "file '%s'\n", strings.ReplaceAll(seg.filePath, "'", `'\''`))
	}
	if _, err := list.WriteString(bw.String()); err != nil {
		_ = list.Close()
		return err
	}
	if err := list.Close(); err != nil {
		return err
	}
	args := []string{
		"-hide_banner", "-loglevel", "error", "-nostdin",
		"-f", "concat", "-safe", "0", "-i", listName,
		"-map", "0:v:0?", "-map", "0:a:0?", "-c", "copy",
		"-movflags", "+frag_keyframe+empty_moov+default_base_moof",
		"-f", "mp4", "pipe:1",
	}
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	cmd.Stdout = w
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 400 {
			msg = msg[:400]
		}
		return fmt.Errorf("ffmpeg export: %s", logx.Redact(msg))
	}
	return nil
}

// UsedByCamera returns a quick per-camera byte map (for UI).
func (a *Archive) UsedByCamera() map[string]int64 {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := map[string]int64{}
	for id, cs := range a.cameras {
		out[id] = cs.totalSize
	}
	return out
}
