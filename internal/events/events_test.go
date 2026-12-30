package events

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMotionLifecycleAndReload(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	e, err := st.SetMotion("cam-a", true, SourceONVIF, base)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Active() || e.Type != TypeMotion {
		t.Fatalf("unexpected event: %+v", e)
	}
	// Duplicate true must not create another event.
	dup, _ := st.SetMotion("cam-a", true, SourceONVIF, base.Add(time.Second))
	if dup.ID != e.ID {
		t.Fatal("duplicate active motion event created")
	}
	closed, err := st.SetMotion("cam-a", false, SourceONVIF, base.Add(20*time.Second))
	if err != nil || closed.End.IsZero() {
		t.Fatalf("close event: %+v %v", closed, err)
	}
	if _, ok := st.Active("cam-a"); ok {
		t.Fatal("event must not be active after false")
	}
	if !st.HasMotion("cam-a", base.Add(15*time.Second), base.Add(16*time.Second), 5*time.Second, 5*time.Second) {
		t.Fatal("motion should cover segment inside event")
	}
	if st.HasMotion("cam-a", base.Add(40*time.Second), base.Add(50*time.Second), 5*time.Second, 5*time.Second) {
		t.Fatal("motion must not cover distant segment")
	}
	if !st.HasMotion("cam-a", base.Add(20*time.Second), base.Add(21*time.Second), 0, 5*time.Second) {
		t.Fatal("post-roll should cover segment after event")
	}
	// Simulated restart: files are the source of truth.
	st2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	evs := st2.Query(Filter{CameraID: "cam-a", Limit: 10})
	if len(evs) != 1 || !evs[0].End.Equal(closed.End) {
		t.Fatalf("reloaded events = %+v", evs)
	}
}

func TestActiveEventClosedOnReload(t *testing.T) {
	dir := t.TempDir()
	st, _ := Open(dir)
	start := time.Now().UTC().Add(-10 * time.Minute).Truncate(time.Second)
	if _, err := st.SetMotion("cam-b", true, SourceONVIF, start); err != nil {
		t.Fatal(err)
	}
	st2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st2.Active("cam-b"); ok {
		t.Fatal("unclosed event after crash must not stay active forever")
	}
	evs := st2.Query(Filter{CameraID: "cam-b"})
	if len(evs) != 1 || evs[0].Active() {
		t.Fatalf("expected one closed event, got %+v", evs)
	}
}

func TestCleanupAndStale(t *testing.T) {
	dir := t.TempDir()
	st, _ := Open(dir)
	old := time.Now().UTC().AddDate(0, 0, -40)
	if _, err := st.SetMotion("cam-c", true, SourceONVIF, old); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetMotion("cam-c", false, SourceONVIF, old.Add(10*time.Second)); err != nil {
		t.Fatal(err)
	}
	if n, err := st.Cleanup(time.Now().UTC().AddDate(0, 0, -30)); err != nil || n == 0 {
		t.Fatalf("cleanup removed %d, err %v", n, err)
	}
	if got := len(st.Query(Filter{CameraID: "cam-c"})); got != 0 {
		t.Fatalf("old events still in memory: %d", got)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "events", "*", "*.jsonl"))
	if len(files) != 0 {
		if _, err := os.Stat(files[0]); !os.IsNotExist(err) {
			t.Errorf("old event file still exists: %s", files[0])
		}
	}

	now := time.Now().UTC()
	if _, err := st.SetMotion("cam-d", true, SourceONVIF, now.Add(-10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := st.CloseStale(now, 5*time.Minute); n != 1 {
		t.Fatalf("CloseStale = %d", n)
	}
}
