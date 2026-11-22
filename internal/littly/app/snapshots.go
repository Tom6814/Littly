package app

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

type SnapshotInfo struct {
	ID      string    `json:"id"`
	Bytes   int64     `json:"bytes"`
	Created time.Time `json:"created_at"`
	Files   int       `json:"files"`
}

func (s *Service) snapshotDir() string { return filepath.Join(s.dataDir, "snapshots") }

// CreateSnapshot tars her workspace into data/snapshots and records an
// artifact. Snapshot files are never included in later snapshots.
func (s *Service) CreateSnapshot() (SnapshotInfo, error) {
	if err := os.MkdirAll(s.snapshotDir(), 0o700); err != nil {
		return SnapshotInfo{}, err
	}
	id := time.Now().Format("20060102-150405.000000000")
	name := "snapshot-" + id + ".tar.gz"
	full := filepath.Join(s.snapshotDir(), name)
	f, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return SnapshotInfo{}, err
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	root := s.Config().Workbench.Dir
	files := 0
	walkErr := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == "home/snapshots" || strings.HasPrefix(rel, "home/snapshots/") {
			return nil
		}
		if !info.Mode().IsRegular() && !info.IsDir() {
			return fmt.Errorf("unsupported workspace file")
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = rel
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			files++
			src, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(tw, src)
			_ = src.Close()
			return err
		}
		return nil
	})
	if walkErr != nil {
		_ = tw.Close()
		_ = gz.Close()
		_ = os.Remove(full)
		return SnapshotInfo{}, walkErr
	}
	if err := tw.Close(); err != nil {
		return SnapshotInfo{}, err
	}
	if err := gz.Close(); err != nil {
		return SnapshotInfo{}, err
	}
	if st, err := os.Stat(full); err == nil {
		_ = s.st.Mutate(func(state *store.State) error {
			state.Artifacts = append(state.Artifacts, store.Artifact{ID: store.NewID("art"), Kind: "snapshot", Title: "工作台快照 " + id, Path: full, Bytes: st.Size(), CreatedAt: nowUTC()})
			s.st.AppendEvent(state, "snapshot", "拍了一张快照", id, "", "")
			return nil
		})
		return SnapshotInfo{ID: name, Bytes: st.Size(), Created: st.ModTime(), Files: files}, nil
	}
	return SnapshotInfo{ID: name, Files: files}, nil
}

func (s *Service) ListSnapshots() ([]SnapshotInfo, error) {
	entries, err := os.ReadDir(s.snapshotDir())
	if err != nil {
		if os.IsNotExist(err) {
			return []SnapshotInfo{}, nil
		}
		return nil, err
	}
	out := make([]SnapshotInfo, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".tar.gz") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, SnapshotInfo{ID: e.Name(), Bytes: info.Size(), Created: info.ModTime(), Files: -1})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}

// RestoreSnapshot extracts a snapshot back into the workspace with traversal
// guards. It overwrites files; callers should snapshot first if needed.
func (s *Service) RestoreSnapshot(id string) (int, error) {
	if strings.ContainsAny(id, `/\`) || !strings.HasSuffix(id, ".tar.gz") {
		return 0, fmt.Errorf("bad snapshot id")
	}
	f, err := os.Open(filepath.Join(s.snapshotDir(), id))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, err
	}
	defer gz.Close()
	root := s.Config().Workbench.Dir
	if err := os.MkdirAll(root, 0700); err != nil {
		return 0, err
	}
	rooted, err := os.OpenRoot(root)
	if err != nil {
		return 0, err
	}
	defer rooted.Close()
	stage, err := os.MkdirTemp(s.dataDir, "snapshot-restore-")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(stage)
	tr := tar.NewReader(gz)
	type member struct {
		name      string
		mode      os.FileMode
		directory bool
	}
	members := []member{}
	seen := map[string]bool{}
	var total int64
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, err
		}
		name := path.Clean(hdr.Name)
		if name == "." || path.IsAbs(hdr.Name) || strings.Contains(hdr.Name, "\\") || name == ".." || strings.HasPrefix(name, "../") || seen[name] {
			return 0, fmt.Errorf("invalid snapshot member")
		}
		if len(members) >= 10000 || hdr.Size < 0 || hdr.Size > 64<<20 || total+hdr.Size > 256<<20 {
			return 0, fmt.Errorf("snapshot size limit exceeded")
		}
		seen[name] = true
		total += hdr.Size
		mode := os.FileMode(hdr.Mode) & 0777
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(filepath.Join(stage, name), 0700); err != nil {
				return 0, err
			}
			members = append(members, member{name, mode, true})
		case tar.TypeReg, tar.TypeRegA:
			dst := filepath.Join(stage, name)
			if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
				return 0, err
			}
			out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return 0, err
			}
			_, copyErr := io.CopyN(out, tr, hdr.Size)
			closeErr := out.Close()
			if copyErr != nil {
				return 0, copyErr
			}
			if closeErr != nil {
				return 0, closeErr
			}
			members = append(members, member{name, mode, false})
		default:
			return 0, fmt.Errorf("unsupported snapshot member")
		}
	}
	remaining, err := io.Copy(io.Discard, io.LimitReader(gz, 1<<20))
	if err != nil {
		return 0, err
	}
	if remaining == 1<<20 {
		return 0, fmt.Errorf("snapshot trailing data limit exceeded")
	}
	// Validate every destination before touching existing data. os.Root also
	// confines symlink resolution during the subsequent writes.
	for _, m := range members {
		parts := strings.Split(m.name, "/")
		for i := 1; i <= len(parts); i++ {
			p := strings.Join(parts[:i], "/")
			info, err := rooted.Lstat(p)
			if err == nil && info.Mode()&os.ModeSymlink != 0 {
				return 0, fmt.Errorf("snapshot destination contains symlink")
			}
			if err != nil && !os.IsNotExist(err) {
				return 0, err
			}
		}
	}
	n := 0
	for _, m := range members {
		if m.directory {
			if err := rooted.MkdirAll(m.name, m.mode|0700); err != nil {
				return n, err
			}
			continue
		}
		if err := rooted.MkdirAll(path.Dir(m.name), 0700); err != nil {
			return n, err
		}
		// Write a new file and atomically replace each destination after validation.
		tmp := m.name + ".restore-" + store.NewID("tmp")
		out, err := rooted.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, m.mode&0700)
		if err != nil {
			return n, err
		}
		src, err := os.Open(filepath.Join(stage, m.name))
		if err != nil {
			out.Close()
			rooted.Remove(tmp)
			return n, err
		}
		_, copyErr := io.Copy(out, src)
		src.Close()
		closeErr := out.Close()
		if copyErr != nil {
			rooted.Remove(tmp)
			return n, copyErr
		}
		if closeErr != nil {
			rooted.Remove(tmp)
			return n, closeErr
		}
		if err := rooted.Rename(tmp, m.name); err != nil {
			rooted.Remove(tmp)
			return n, err
		}
		n++
	}
	return n, nil
}
