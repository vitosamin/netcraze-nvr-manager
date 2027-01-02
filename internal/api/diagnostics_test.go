package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vitosamin/netcraze-nvr-manager/internal/app"
	"github.com/vitosamin/netcraze-nvr-manager/internal/config"
)

func TestDiagnosticsBundleIsCompleteAndSanitized(t *testing.T) {
	root := t.TempDir()
	configDir := filepath.Join(root, "config")
	stateDir := filepath.Join(root, "state")
	runtimeDir := filepath.Join(root, "runtime")
	a, err := app.New(app.Options{
		ConfigDir: configDir, StateDir: stateDir, RuntimeDir: runtimeDir,
		Version: "0.1.4-test", Commit: "abc1234", BuildDate: "2027-01-02T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	defer a.Logger.Close()

	now := time.Now()
	cam := config.Camera{
		ID: "cam-diagtest", Name: "diag test", Enabled: true, Source: config.SourceRTSP,
		RecordMode: config.RecordOff, RetentionDays: 1, LiveStream: config.LiveSub,
		MainURL:   "rtsp://admin:SUPERSECRET@192.0.2.10:554/Streaming/Channels/101",
		SubURL:    "rtsp://admin:SUPERSECRET@192.0.2.10:554/Streaming/Channels/102",
		CreatedAt: now, UpdatedAt: now,
	}
	if err := a.ConfigStore.SetCameras([]config.Camera{cam}); err != nil {
		t.Fatalf("SetCameras: %v", err)
	}
	rawConsole := "boot rtsp://admin:SUPERSECRET@192.0.2.10:554/Streaming/Channels/101\n"
	if err := os.WriteFile(filepath.Join(stateDir, "console.log"), []byte(rawConsole), 0o600); err != nil {
		t.Fatalf("write console.log: %v", err)
	}

	s := &Server{app: a, startedAt: now.Add(time.Minute)}
	blob, filename, err := s.buildDiagnostics()
	if err != nil {
		t.Fatalf("buildDiagnostics: %v", err)
	}
	if !strings.HasPrefix(filename, "netcraze-nvr-diagnostics-") || !strings.HasSuffix(filename, ".zip") {
		t.Fatalf("unexpected filename %q", filename)
	}
	if bytes.Contains(blob, []byte("SUPERSECRET")) {
		t.Fatal("diagnostic bundle contains a camera password")
	}

	zr, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil {
		t.Fatalf("zip: %v", err)
	}
	files := map[string][]byte{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read %s: %v", f.Name, err)
		}
		files[f.Name] = data
	}

	for _, name := range []string{
		"README.txt", "manifest.json", "system.json", "cameras.json", "config.json",
		"events.json", "environment.json", "logs/app.log", "logs/console.log",
	} {
		if _, ok := files[name]; !ok {
			t.Errorf("bundle is missing %s", name)
		}
	}
	for _, name := range []string{"cameras.enc", "master.key", "users.json", "initial-admin-password"} {
		if _, ok := files[name]; ok {
			t.Errorf("bundle must not contain %s", name)
		}
	}
	if strings.Contains(string(files["logs/console.log"]), "SUPERSECRET") {
		t.Error("console.log was not redacted")
	}
	if !strings.Contains(string(files["logs/console.log"]), "***") {
		t.Error("console.log has no masked URL")
	}

	var manifest diagnosticsManifest
	if err := json.Unmarshal(files["manifest.json"], &manifest); err != nil {
		t.Fatalf("manifest.json: %v", err)
	}
	if manifest.Kind != diagnosticsKind || manifest.Version != diagnosticsVersion {
		t.Errorf("unexpected manifest kind/version: %+v", manifest)
	}
	if manifest.AppVersion != "0.1.4-test" || manifest.Commit != "abc1234" {
		t.Errorf("manifest version/commit = %+v", manifest)
	}
	if len(manifest.Files) == 0 {
		t.Error("manifest has no file list")
	}

	var status map[string]any
	if err := json.Unmarshal(files["system.json"], &status); err != nil {
		t.Fatalf("system.json: %v", err)
	}
	if status["version"] != "0.1.4-test" {
		t.Errorf("status version = %v", status["version"])
	}
	system, _ := status["system"].(map[string]any)
	if system["commit"] != "abc1234" || system["build_date"] != "2027-01-02T00:00:00Z" {
		t.Errorf("system build info = %#v", system)
	}

	var cameras struct {
		Cameras []cameraView `json:"cameras"`
	}
	if err := json.Unmarshal(files["cameras.json"], &cameras); err != nil {
		t.Fatalf("cameras.json: %v", err)
	}
	if len(cameras.Cameras) != 1 {
		t.Fatalf("cameras count = %d, want 1", len(cameras.Cameras))
	}
	if !strings.Contains(cameras.Cameras[0].MainURLMasked, "***") {
		t.Errorf("camera URL not masked: %q", cameras.Cameras[0].MainURLMasked)
	}
	if strings.Contains(string(files["cameras.json"]), "SUPERSECRET") {
		t.Error("cameras.json contains a camera password")
	}
}
