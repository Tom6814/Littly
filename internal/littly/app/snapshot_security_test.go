package app

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func TestRestoreRejectsArchiveBeforeOverwriting(t *testing.T) {
	for _, bad := range []string{"../escape", "/absolute", "symlink", "oversized"} {
		t.Run(bad, func(t *testing.T) {
			s := newTestService(t)
			os.MkdirAll(s.snapshotDir(), 0700)
			original := filepath.Join(s.cfg.Workbench.Dir, "original.txt")
			os.WriteFile(original, []byte("keep"), 0600)
			f, err := os.Create(filepath.Join(s.snapshotDir(), "bad.tar.gz"))
			if err != nil {
				t.Fatal(err)
			}
			gz := gzip.NewWriter(f)
			tw := tar.NewWriter(gz)
			tw.WriteHeader(&tar.Header{Name: "original.txt", Typeflag: tar.TypeReg, Mode: 0600, Size: 7})
			tw.Write([]byte("replace"))
			hdr := &tar.Header{Name: bad, Typeflag: tar.TypeReg, Mode: 0600}
			if bad == "symlink" {
				hdr.Typeflag = tar.TypeSymlink
				hdr.Linkname = "/tmp"
			}
			if bad == "oversized" {
				hdr.Size = 65 << 20
			}
			tw.WriteHeader(hdr)
			tw.Close()
			gz.Close()
			f.Close()
			if _, err := s.RestoreSnapshot("bad.tar.gz"); err == nil {
				t.Fatal("accepted unsafe archive")
			}
			b, _ := os.ReadFile(original)
			if string(b) != "keep" {
				t.Fatal("mutated workspace before validation")
			}
		})
	}
}
func TestRestoreRejectsExistingSymlink(t *testing.T) {
	s := newTestService(t)
	os.MkdirAll(s.snapshotDir(), 0700)
	outside := t.TempDir()
	os.Symlink(outside, filepath.Join(s.cfg.Workbench.Dir, "escape"))
	f, _ := os.Create(filepath.Join(s.snapshotDir(), "bad.tar.gz"))
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "escape/file", Typeflag: tar.TypeReg, Mode: 0600, Size: 1})
	tw.Write([]byte("x"))
	tw.Close()
	gz.Close()
	f.Close()
	if _, err := s.RestoreSnapshot("bad.tar.gz"); err == nil {
		t.Fatal("followed symlink")
	}
	if _, err := os.Stat(filepath.Join(outside, "file")); !os.IsNotExist(err) {
		t.Fatal("escaped workspace")
	}
}
