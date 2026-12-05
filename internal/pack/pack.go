// Package pack collects a function's files and zips them the same way every time: entries sorted by path, one fixed
// timestamp (1980-01-01), and fixed permissions (0644, or 0755 for files that can be run), so the same files give a
// byte-identical zip on any machine.
//
// Include and exclude patterns are paths relative to the folder of maizehost.yaml, with forward slashes:
//   - * and ? match within one folder or file name, [abc] matches one of those characters;
//   - ** matches any number of folders (also none): dist/** is everything in dist, **/*.map is every .map file;
//   - a pattern that names a folder takes everything in it: node_modules is the same as node_modules/**.
//
// A file is packed when it matches an include pattern (or there are none) and no exclude pattern. .git/, .maizehost/
// and the yaml itself are never packed.
package pack

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ZipTime is the one timestamp every entry gets.
var ZipTime = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// AlwaysExcluded are never packed (the yaml itself is added by Collect).
var AlwaysExcluded = []string{".git", ".maizehost"}

// File is one file to pack.
type File struct {
	Path string // relative to the folder, with forward slashes
	Abs  string
	Size int64
	Exec bool
}

// Match tells whether the relative path name (forward slashes) is matched by pattern, or lies inside a folder that is.
func Match(pattern, name string) bool {
	pat := splitPath(normalize(pattern))
	parts := splitPath(name)
	if len(pat) == 0 {
		return false
	}
	// The path itself, or any folder above it.
	for i := len(parts); i >= 1; i-- {
		if matchParts(pat, parts[:i]) {
			return true
		}
	}
	return false
}

func normalize(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	for strings.HasPrefix(p, "./") {
		p = p[2:]
	}
	return strings.Trim(p, "/")
}

func splitPath(p string) []string {
	var out []string
	for _, s := range strings.Split(p, "/") {
		if s != "" && s != "." {
			out = append(out, s)
		}
	}
	return out
}

func matchParts(pat, parts []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			// Collapse repeated **, then try every split.
			for len(pat) > 0 && pat[0] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 0 {
				return true
			}
			for i := 0; i <= len(parts); i++ {
				if matchParts(pat, parts[i:]) {
					return true
				}
			}
			return false
		}
		if len(parts) == 0 {
			return false
		}
		ok, err := path.Match(pat[0], parts[0])
		if err != nil || !ok {
			return false
		}
		pat, parts = pat[1:], parts[1:]
	}
	return len(parts) == 0
}

func matchAny(patterns []string, name string) bool {
	for _, p := range patterns {
		if Match(p, name) {
			return true
		}
	}
	return false
}

// Collect lists the files under dir to pack, sorted by path. skip are relative paths never packed (the yaml).
func Collect(dir string, include, exclude, skip []string) ([]File, error) {
	never := append(append([]string{}, AlwaysExcluded...), skip...)
	var files []File
	err := filepath.WalkDir(dir, func(abs string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("couldn't read %s: %w", displayPath(dir, abs), unwrapPath(err))
		}
		rel, rerr := filepath.Rel(dir, abs)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		if rel == "." {
			return nil
		}
		if d.IsDir() {
			// A folder that's excluded takes everything in it.
			if matchAny(never, rel) || matchAny(exclude, rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if matchAny(never, rel) || matchAny(exclude, rel) {
			return nil
		}
		if len(include) > 0 && !matchAny(include, rel) {
			return nil
		}
		info, ierr := os.Stat(abs) // follows a link to a file; folders behind links aren't walked
		if ierr != nil {
			return fmt.Errorf("couldn't read %s: %w", rel, unwrapPath(ierr))
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		files = append(files, File{Path: rel, Abs: abs, Size: info.Size(), Exec: info.Mode().Perm()&0o111 != 0})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

func displayPath(dir, abs string) string {
	if rel, err := filepath.Rel(dir, abs); err == nil {
		return filepath.ToSlash(rel)
	}
	return abs
}

func unwrapPath(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// Zip writes files as a deterministic zip to w.
func Zip(files []File, w io.Writer) error {
	sorted := append([]File(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	zw := zip.NewWriter(w)
	for _, f := range sorted {
		h := &zip.FileHeader{Name: f.Path, Method: zip.Deflate, Modified: ZipTime}
		mode := fs.FileMode(0o644)
		if f.Exec {
			mode = 0o755
		}
		h.SetMode(mode)
		ew, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		in, err := os.Open(f.Abs)
		if err != nil {
			return fmt.Errorf("couldn't read %s: %w", f.Path, unwrapPath(err))
		}
		_, err = io.Copy(ew, in)
		in.Close()
		if err != nil {
			return fmt.Errorf("couldn't read %s: %w", f.Path, unwrapPath(err))
		}
	}
	return zw.Close()
}

// ZipBytes is Zip into memory.
func ZipBytes(files []File) ([]byte, error) {
	var buf bytes.Buffer
	if err := Zip(files, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// HumanSize is n bytes in plain words: 812 B, 3.4 KB, 12.0 MB.
func HumanSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}
