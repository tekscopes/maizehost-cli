package pack

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestMatch(t *testing.T) {
	cases := []struct {
		pattern, name string
		want          bool
	}{
		{"dist/**", "dist/a.js", true},
		{"dist/**", "dist/x/y/z.js", true},
		{"dist/**", "dist", true},
		{"dist/**", "distro/a.js", false},
		{"dist/**", "src/dist/a.js", false},
		{"package.json", "package.json", true},
		{"package.json", "node_modules/x/package.json", false},
		{"node_modules", "node_modules/x/index.js", true},
		{"node_modules/", "node_modules/x/index.js", true},
		{"./src/*.js", "src/a.js", true},
		{"src/*.js", "src/sub/a.js", false},
		{"**/*.map", "a.map", true},
		{"**/*.map", "dist/x/a.map", true},
		{"**/*.map", "dist/x/a.js", false},
		{"*.zip", "build.zip", true},
		{"*.zip", "out/build.zip", false},
		{".env*", ".env", true},
		{".env*", ".env.local", true},
		{".env*", "config/.env", false},
		{"src/**/test/**", "src/a/b/test/c.js", true},
		{"src/**/test/**", "src/test/c.js", true},
		{"src/**/test/**", "src/a/c.js", false},
		{"**", "anything/at/all", true},
		{"a?c.txt", "abc.txt", true},
		{"[ab].txt", "b.txt", true},
		{"[ab].txt", "c.txt", false},
		{"dist\\**", "dist/a.js", true},
	}
	for _, c := range cases {
		if got := Match(c.pattern, c.name); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.pattern, c.name, got, c.want)
		}
	}
}

func write(t *testing.T, dir, rel, content string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func paths(files []File) string {
	out := make([]string, len(files))
	for i, f := range files {
		out[i] = f.Path
	}
	return strings.Join(out, ",")
}

func tree(t *testing.T) string {
	dir := t.TempDir()
	for _, f := range []string{
		"maizehost.yaml", "package.json", "dist/index.js", "dist/lib/util.js", "dist/index.js.map",
		"src/index.ts", ".env", ".env.local", "old.zip", ".git/HEAD", ".maizehost/build.zip",
		"node_modules/left-pad/index.js", "node_modules/left-pad/package.json",
	} {
		write(t, dir, f, "content of "+f, 0o644)
	}
	return dir
}

func TestCollectEverythingByDefault(t *testing.T) {
	dir := tree(t)
	files, err := Collect(dir, nil, []string{".env*", "*.zip"}, []string{"maizehost.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	want := "dist/index.js,dist/index.js.map,dist/lib/util.js,node_modules/left-pad/index.js,node_modules/left-pad/package.json,package.json,src/index.ts"
	if got := paths(files); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestCollectIncludeExclude(t *testing.T) {
	dir := tree(t)
	files, err := Collect(dir, []string{"dist/**", "package.json", "node_modules"}, []string{"**/*.map", "node_modules/left-pad/package.json"}, []string{"maizehost.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	want := "dist/index.js,dist/lib/util.js,node_modules/left-pad/index.js,package.json"
	if got := paths(files); got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}

func TestAlwaysExcludedEvenWhenIncluded(t *testing.T) {
	dir := tree(t)
	files, err := Collect(dir, []string{"**"}, nil, []string{"maizehost.yaml"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasPrefix(f.Path, ".git/") || strings.HasPrefix(f.Path, ".maizehost/") || f.Path == "maizehost.yaml" {
			t.Fatalf("%s should never be packed", f.Path)
		}
	}
}

func TestZipIsDeterministic(t *testing.T) {
	a, b := t.TempDir(), t.TempDir()
	// The same files, written in a different order, with different times (and umask-independent modes).
	names := []string{"z.txt", "a/b.txt", "a/a.txt", "m.js"}
	for i, n := range names {
		write(t, a, n, "hello "+n, 0o644)
		write(t, b, names[len(names)-1-i], "hello "+names[len(names)-1-i], 0o644)
	}
	write(t, a, "run.sh", "#!/bin/sh\necho hi\n", 0o755)
	write(t, b, "run.sh", "#!/bin/sh\necho hi\n", 0o755)
	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	filepath.Walk(a, func(p string, _ os.FileInfo, _ error) error { return os.Chtimes(p, old, old) })

	za := mustZip(t, a)
	zb := mustZip(t, b)
	if !bytes.Equal(za, zb) {
		t.Fatal("the same files gave different zips")
	}
	if again := mustZip(t, a); !bytes.Equal(za, again) {
		t.Fatal("zipping twice gave different zips")
	}

	r, err := zip.NewReader(bytes.NewReader(za), int64(len(za)))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range r.File {
		got = append(got, f.Name)
		if !f.Modified.UTC().Equal(ZipTime) {
			t.Fatalf("%s has time %v", f.Name, f.Modified)
		}
		wantMode := os.FileMode(0o644)
		if f.Name == "run.sh" && runtime.GOOS != "windows" {
			wantMode = 0o755
		}
		if f.Mode().Perm() != wantMode {
			t.Fatalf("%s has mode %v, want %v", f.Name, f.Mode().Perm(), wantMode)
		}
		rc, _ := f.Open()
		body, _ := io.ReadAll(rc)
		rc.Close()
		if f.Name != "run.sh" && string(body) != "hello "+f.Name {
			t.Fatalf("%s has %q", f.Name, body)
		}
	}
	if strings.Join(got, ",") != "a/a.txt,a/b.txt,m.js,run.sh,z.txt" {
		t.Fatalf("entries not sorted: %v", got)
	}
}

func TestZipChangesWhenContentChanges(t *testing.T) {
	a := t.TempDir()
	write(t, a, "index.js", "one", 0o644)
	first := mustZip(t, a)
	write(t, a, "index.js", "two", 0o644)
	if bytes.Equal(first, mustZip(t, a)) {
		t.Fatal("different content gave the same zip")
	}
}

func mustZip(t *testing.T, dir string) []byte {
	t.Helper()
	files, err := Collect(dir, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	z, err := ZipBytes(files)
	if err != nil {
		t.Fatal(err)
	}
	return z
}

func TestHumanSize(t *testing.T) {
	for n, want := range map[int64]string{812: "812 B", 3482: "3.4 KB", 5 * 1024 * 1024: "5.0 MB"} {
		if got := HumanSize(n); got != want {
			t.Errorf("HumanSize(%d) = %q, want %q", n, got, want)
		}
	}
}
