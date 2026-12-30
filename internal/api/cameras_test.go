package api

import (
	"testing"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/app"
	"github.com/vitosamin/netcraze-nvr-manager/internal/recorder"
)

func TestCameraOnline(t *testing.T) {
	now := time.Now()
	ttl := 10 * time.Minute
	fresh := now.Add(-time.Minute)
	stale := now.Add(-time.Hour)

	tests := []struct {
		name    string
		enabled bool
		rt      app.RuntimeInfo
		rec     *recorder.Status
		want    bool
	}{
		{
			name:    "disabled",
			enabled: false,
			rt:      app.RuntimeInfo{ProbeAt: fresh, EventState: app.EventStateSubscribed},
			rec:     &recorder.Status{State: recorder.StateRecording},
			want:    false,
		},
		{
			name:    "recording wins over probe error",
			enabled: true,
			rt:      app.RuntimeInfo{ProbeAt: fresh, ProbeError: "ffprobe: connection refused"},
			rec:     &recorder.Status{State: recorder.StateRecording},
			want:    true,
		},
		{
			name:    "recording without probe",
			enabled: true,
			rt:      app.RuntimeInfo{},
			rec:     &recorder.Status{State: recorder.StateRecording},
			want:    true,
		},
		{
			name:    "fresh probe success",
			enabled: true,
			rt:      app.RuntimeInfo{ProbeAt: fresh},
			want:    true,
		},
		{
			name:    "fresh probe error without recording",
			enabled: true,
			rt:      app.RuntimeInfo{ProbeAt: fresh, ProbeError: "ffprobe: error"},
			rec:     &recorder.Status{State: recorder.StateReconnecting},
			want:    false,
		},
		{
			name:    "stale probe and event subscription",
			enabled: true,
			rt:      app.RuntimeInfo{ProbeAt: stale, ProbeError: "ffprobe: error", EventState: app.EventStateSubscribed},
			want:    true,
		},
		{
			name:    "nothing known",
			enabled: true,
			rt:      app.RuntimeInfo{EventState: app.EventStateError},
			want:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cameraOnline(tc.enabled, tc.rt, tc.rec, ttl, now); got != tc.want {
				t.Fatalf("cameraOnline() = %v, want %v", got, tc.want)
			}
		})
	}
}
