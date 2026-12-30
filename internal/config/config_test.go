package config

import (
	"testing"
	"time"
)

func d(s string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	if err != nil {
		panic(err)
	}
	return t
}

func TestScheduleWindows(t *testing.T) {
	// 2026-12-29 is Tuesday (ISO day 2).
	w := ScheduleWindow{Days: []int{2}, Start: "09:00", End: "18:00"}
	cases := []struct {
		at   string
		want bool
	}{
		{"2026-12-29 08:59", false},
		{"2026-12-29 09:00", true},
		{"2026-12-29 17:59", true},
		{"2026-12-29 18:00", false},
		{"2026-12-30 10:00", false},
	}
	for _, c := range cases {
		if got := WindowActive(w, d(c.at)); got != c.want {
			t.Errorf("%s: got %v, want %v", c.at, got, c.want)
		}
	}
	// Overnight window belongs to the day it starts on.
	night := ScheduleWindow{Days: []int{2}, Start: "22:00", End: "06:00"}
	for _, c := range []struct {
		at   string
		want bool
	}{
		{"2026-12-29 21:59", false},
		{"2026-12-29 22:00", true},
		{"2026-12-30 05:59", true},
		{"2026-12-30 06:00", false},
		{"2026-12-30 22:00", false},
		{"2026-12-29 05:00", false},
	} {
		if got := WindowActive(night, d(c.at)); got != c.want {
			t.Errorf("night %s: got %v, want %v", c.at, got, c.want)
		}
	}
	allday := ScheduleWindow{Days: []int{2}, Start: "00:00", End: "00:00"}
	if !WindowActive(allday, d("2026-12-29 03:00")) {
		t.Error("all-day window should be active on Tuesday")
	}
	if WindowActive(allday, d("2026-12-30 03:00")) {
		t.Error("all-day window should not be active on Wednesday")
	}
}

func TestScheduleActive(t *testing.T) {
	ws := []ScheduleWindow{
		{Days: []int{1, 2, 3, 4, 5}, Start: "08:00", End: "20:00"},
		{Days: []int{6, 7}, Start: "10:00", End: "16:00"},
	}
	if !ScheduleActive(ws, d("2026-12-29 09:00")) {
		t.Error("Tuesday 09:00 should be active")
	}
	if ScheduleActive(ws, d("2026-12-29 21:00")) {
		t.Error("Tuesday 21:00 should be inactive")
	}
}

func TestConfigValidation(t *testing.T) {
	c := Default()
	if err := c.Validate(); err != nil {
		t.Fatalf("default config must validate: %v", err)
	}
	bad := c
	bad.Server.Listen = "no-port"
	if err := bad.Validate(); err == nil {
		t.Error("bad listen address must fail")
	}
	bad = c
	bad.Live.APIListen = "0.0.0.0:11984"
	if err := bad.Validate(); err == nil {
		t.Error("non-loopback go2rtc API must fail")
	}
	bad = c
	bad.Storage.MaxBytes = bad.Storage.MinFreeBytes / 2
	if err := bad.Validate(); err == nil {
		t.Error("max smaller than min free must fail")
	}
}

func TestMaskURL(t *testing.T) {
	cases := map[string]string{
		"rtsp://admin:secret@192.168.1.10/stream?token=abc&channel=1": "rtsp://admin:***@192.168.1.10/stream?token=***&channel=1",
		"rtsp://192.168.1.10/live":                                    "rtsp://192.168.1.10/live",
	}
	for in, want := range cases {
		if got := MaskURL(in); got != want {
			t.Errorf("MaskURL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeCamera(t *testing.T) {
	now := time.Now()
	cam := Camera{
		ID: "cam-abc123", Name: " Front door ", Enabled: true, Source: SourceRTSP,
		MainURL: "rtsp://192.168.1.10/main", RecordMode: RecordContinuous,
	}
	if err := NormalizeCamera(&cam, now); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if cam.Name != "Front door" || cam.RetentionDays != 7 || cam.LiveStream != LiveSub {
		t.Errorf("defaults not applied: %+v", cam)
	}
	cam.RecordMode = RecordMotion
	if err := NormalizeCamera(&cam, now); err != nil {
		// Normalize itself does not know ONVIF capabilities; API must reject it.
		t.Fatalf("normalize motion: %v", err)
	}
	if cam.MotionPreSec == 0 || cam.MotionPostSec == 0 {
		t.Error("motion pre/post defaults should be set")
	}
}
