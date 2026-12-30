package archive

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

type fakeCoverage struct {
	covered map[string]bool
}

func (f fakeCoverage) HasMotion(cameraID string, from, to time.Time, pre, post time.Duration) bool {
	return f.covered[cameraID]
}

func writeSegment(t *testing.T, root, cam string, start time.Time, size int, mtime time.Time) {
	t.Helper()
	dir := filepath.Join(root, cam)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	name := start.UTC().Format("20060102-150405") + ".mp4"
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestIndexRecoveryAndQuery(t *testing.T) {
	root := t.TempDir()
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	for i := 0; i < 4; i++ {
		start := base.Add(time.Duration(i) * time.Minute)
		writeSegment(t, root, "cam-aaaaaa", start, 1000+i, start.Add(58*time.Second))
	}
	writeSegment(t, root, "cam-aaaaaa", base.Add(-time.Minute), 500, base.Add(-time.Minute+58*time.Second))
	ar := New(nil)
	ar.SetRoot(root, filepath.Join(root, "exports"), 60)
	if err := ar.Sync(true); err != nil {
		t.Fatal(err)
	}
	stats := ar.Stats()
	if stats.Segments != 5 {
		t.Fatalf("segments = %d", stats.Segments)
	}
	segs, trunc := ar.Query(Query{CameraID: "cam-aaaaaa", From: base.Add(30 * time.Second), To: base.Add(2 * time.Minute)})
	if trunc || len(segs) != 2 {
		t.Fatalf("query returned %d truncated=%v", len(segs), trunc)
	}
	if segs[0].Start.Before(base) || segs[0].Ongoing {
		t.Errorf("unexpected first segment: %+v", segs[0])
	}
	// New index instance models a process restart: index must be rebuilt from files.
	ar2 := New(nil)
	ar2.SetRoot(root, filepath.Join(root, "exports"), 60)
	if err := ar2.Sync(false); err != nil {
		t.Fatal(err)
	}
	segs2, _ := ar2.Query(Query{CameraID: "cam-aaaaaa"})
	if len(segs2) != 5 {
		t.Fatalf("recovered %d segments", len(segs2))
	}
	if _, err := ar2.Get(segs2[0].ID); err != nil {
		t.Fatal(err)
	}
}

func TestSegmentAgeAndMotionRetention(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	// cam-old uses continuous retention of 1 day; files are 2 days old.
	old := now.AddDate(0, 0, -2)
	writeSegment(t, root, "cam-old", old, 100, old.Add(58*time.Second))
	writeSegment(t, root, "cam-old", old.Add(time.Minute), 100, old.Add(118*time.Second))
	// cam-motion has two recent segments; one is motion-covered, one is not.
	mStart := now.Add(-20 * time.Minute)
	writeSegment(t, root, "cam-motion", mStart, 100, mStart.Add(58*time.Second))
	nStart := now.Add(-10 * time.Minute)
	writeSegment(t, root, "cam-motion", nStart, 100, nStart.Add(58*time.Second))
	ar := New(nil)
	ar.SetRoot(root, filepath.Join(root, "exports"), 60)
	if err := ar.Sync(true); err != nil {
		t.Fatal(err)
	}
	res := ar.EnforceAge(RetentionOptions{
		Now: now,
		Policies: map[string]Policy{
			"cam-old":    {RetentionDays: 1, RecordMode: "continuous"},
			"cam-motion": {RetentionDays: 7, RecordMode: "motion", MotionPreSec: 5, MotionPostSec: 5},
		},
		Coverage:   fakeCoverage{covered: map[string]bool{"cam-motion": true}},
		MotionHold: time.Minute,
	})
	if res.Deleted != 2 {
		t.Fatalf("deleted = %d, errors=%v", res.Deleted, res.Errors)
	}
	// cam-motion keeps both segments because coverage is true for the camera.
	segs, _ := ar.Query(Query{CameraID: "cam-motion"})
	if len(segs) != 2 {
		t.Fatalf("motion segments = %d", len(segs))
	}
	oldSegs, _ := ar.Query(Query{CameraID: "cam-old"})
	if len(oldSegs) != 0 {
		t.Fatalf("old segments still present: %d", len(oldSegs))
	}
}

func TestMotionWithoutEventsIsDropped(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-10 * time.Minute)
	writeSegment(t, root, "cam-motion", start, 100, start.Add(58*time.Second))
	ar := New(nil)
	ar.SetRoot(root, filepath.Join(root, "exports"), 60)
	if err := ar.Sync(true); err != nil {
		t.Fatal(err)
	}
	res := ar.EnforceAge(RetentionOptions{
		Now: now, Policies: map[string]Policy{"cam-motion": {RetentionDays: 7, RecordMode: "motion"}},
		Coverage: fakeCoverage{covered: map[string]bool{}}, MotionHold: time.Minute,
	})
	if res.Deleted != 1 {
		t.Fatalf("non-event segment should be deleted, got %+v", res)
	}
}

func TestBudgetEvictsOldest(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	for i := 0; i < 5; i++ {
		start := now.Add(-time.Duration(5-i) * time.Minute)
		writeSegment(t, root, "cam-budget", start, 1000, start.Add(58*time.Second))
	}
	ar := New(nil)
	ar.SetRoot(root, filepath.Join(root, "exports"), 60)
	if err := ar.Sync(true); err != nil {
		t.Fatal(err)
	}
	res := ar.EnforceBudget(2500, 10_000, 1000)
	if res.Deleted != 3 || res.FreedBytes != 3000 {
		t.Fatalf("budget result: %+v", res)
	}
	segs, _ := ar.Query(Query{CameraID: "cam-budget"})
	if len(segs) != 2 {
		t.Fatalf("remaining = %d", len(segs))
	}
	if !segs[0].Start.After(now.Add(-3*time.Minute - time.Second)) {
		t.Fatalf("oldest segments were not evicted: %+v", segs)
	}
}
