package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSelectMountLongestPrefix(t *testing.T) {
	mounts := []Mount{
		{Device: "/dev/root", Mountpoint: "/", FSType: "ext4"},
		{Device: "/dev/sda1", Mountpoint: "/tmp/mnt/usb", FSType: "ext4"},
		{Device: "nas:/nvr", Mountpoint: "/tmp/mnt/usb/nas", FSType: "nfs4"},
		{Device: "/dev/sdb1", Mountpoint: "/tmp/mnt/usb2", FSType: "ext4"},
	}
	m, err := SelectMount("/tmp/mnt/usb/archive/cam", mounts)
	if err != nil {
		t.Fatal(err)
	}
	if m.Mountpoint != "/tmp/mnt/usb" {
		t.Errorf("mountpoint = %s", m.Mountpoint)
	}
	m, _ = SelectMount("/tmp/mnt/usb/nas/x", mounts)
	if m.Mountpoint != "/tmp/mnt/usb/nas" {
		t.Errorf("longest prefix not selected: %s", m.Mountpoint)
	}
	m, _ = SelectMount("/tmp/mnt/usb2/x", mounts)
	if m.Mountpoint != "/tmp/mnt/usb2" {
		t.Errorf("sibling prefix confused with child: %s", m.Mountpoint)
	}
}

func TestValidateMount(t *testing.T) {
	allowed := Mount{Mountpoint: "/tmp/mnt/123", FSType: "ext4"}
	if err := ValidateMountForTest("/tmp/mnt/123/nvr", allowed); err != nil {
		t.Errorf("external ext4 mount must be allowed: %v", err)
	}
	if err := ValidateMountForTest("/mnt/data", Mount{Mountpoint: "/", FSType: "ext4"}); err == nil {
		t.Error("root filesystem must be rejected")
	}
	if err := ValidateMountForTest("/tmp/mnt/123", Mount{Mountpoint: "/tmp/mnt/123", FSType: "tmpfs"}); err == nil {
		t.Error("tmpfs must be rejected")
	}
	if err := ValidateMountForTest("/storage/x", Mount{Mountpoint: "/storage", FSType: "ext4"}); err == nil {
		t.Error("router /storage must be rejected")
	}
	if err := ValidateMountForTest("/tmp/mnt/123", Mount{Mountpoint: "/tmp/mnt/123", FSType: "nfs4"}); err != nil {
		t.Errorf("network fs must be allowed: %v", err)
	}
	_ = os.ErrNotExist
}

func TestManagerSkipValidationAndLowSpace(t *testing.T) {
	root := t.TempDir()
	m := New(Options{Root: root, MinFreeBytes: 1 << 20, SkipValidation: true})
	st := m.Check(true)
	if !st.Configured || !st.Valid || st.LowSpace {
		t.Fatalf("temp storage should be valid: %+v", st)
	}
	dir, err := m.PrepareDirs("cam-abcdef")
	if err != nil {
		t.Fatal(err)
	}
	if rel, _ := filepath.Rel(root, dir); rel != filepath.Join("archive", "cam-abcdef") {
		t.Errorf("unexpected camera dir: %s", rel)
	}
	// An impossible reserve means low space, which must stop recorders.
	m.Configure(Options{Root: root, MinFreeBytes: 1 << 60, SkipValidation: true})
	if _, err := m.Ready(); !errors.Is(err, ErrLowSpace) {
		t.Errorf("want ErrLowSpace, got %v", err)
	}
	m.Configure(Options{Root: "", SkipValidation: true})
	if _, err := m.Ready(); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("want ErrNotConfigured, got %v", err)
	}
}

func TestMountParseEscapes(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "mounts")
	data := "/dev/sda1 /tmp/mnt/My\\040Disk ext4 rw 0 0\n"
	if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	mounts, err := ReadMounts(p)
	if err != nil || len(mounts) != 1 {
		t.Fatalf("read mounts: %v %v", mounts, err)
	}
	if mounts[0].Mountpoint != "/tmp/mnt/My Disk" {
		t.Errorf("octal escape not decoded: %q", mounts[0].Mountpoint)
	}
}
