package zipper

import (
	"archive/zip"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func writeFixtureFile(t *testing.T, path, content string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %q: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}

func setupStandardFixtures(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"test/a.txt":          "alpha text",
		"test/b.js":           "console.log('b');",
		"test/foo/a.js":       "console.log('foo/a');",
		"test/foo/b.txt":      "foo beta text",
		"test/foo/bar/bar.js": "export const bar = 42;",
	}
	for rel, content := range files {
		writeFixtureFile(t, filepath.Join(root, rel), content, 0o644)
	}
	return root
}

type zipEntryInfo struct {
	Content string
	Mode    os.FileMode
	ModTime time.Time
}

func readZipEntries(t *testing.T, zipPath string) map[string]zipEntryInfo {
	t.Helper()
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip %q: %v", zipPath, err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Fatalf("close zip %q: %v", zipPath, err)
		}
	}()

	entries := make(map[string]zipEntryInfo, len(r.File))
	for _, f := range r.File {
		if _, exists := entries[f.Name]; exists {
			t.Fatalf("duplicate zip entry found: %q", f.Name)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open zip entry %q: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read zip entry %q: %v", f.Name, err)
		}
		entries[f.Name] = zipEntryInfo{
			Content: string(data),
			Mode:    f.Mode(),
			ModTime: f.Modified,
		}
	}
	return entries
}

func sortedKeys(m map[string]zipEntryInfo) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func TestPluginExec_Patterns(t *testing.T) {
	tests := []struct {
		name     string
		input    []string
		expected []string
	}{
		{
			name:     "single file",
			input:    []string{"./test/a.txt"},
			expected: []string{"test/a.txt"},
		},
		{
			name:     "shallow wildcard",
			input:    []string{"./test/*"},
			expected: []string{"test/a.txt", "test/b.js"},
		},
		{
			name:  "directory without trailing slash",
			input: []string{"./test"},
			expected: []string{
				"test/a.txt",
				"test/b.js",
				"test/foo/a.js",
				"test/foo/b.txt",
				"test/foo/bar/bar.js",
			},
		},
		{
			name:  "directory with trailing slash",
			input: []string{"test/"},
			expected: []string{
				"test/a.txt",
				"test/b.js",
				"test/foo/a.js",
				"test/foo/b.txt",
				"test/foo/bar/bar.js",
			},
		},
		{
			name:  "double star",
			input: []string{"./test/**"},
			expected: []string{
				"test/a.txt",
				"test/b.js",
				"test/foo/a.js",
				"test/foo/b.txt",
				"test/foo/bar/bar.js",
			},
		},
		{
			name:  "double star wildcard",
			input: []string{"./test/**/*"},
			expected: []string{
				"test/a.txt",
				"test/b.js",
				"test/foo/a.js",
				"test/foo/b.txt",
				"test/foo/bar/bar.js",
			},
		},
		{
			name:     "shallow extension",
			input:    []string{"./test/*.txt"},
			expected: []string{"test/a.txt"},
		},
		{
			name:     "recursive txt",
			input:    []string{"./test/**/*.txt"},
			expected: []string{"test/a.txt", "test/foo/b.txt"},
		},
		{
			name:     "recursive js",
			input:    []string{"./test/**/*.js"},
			expected: []string{"test/b.js", "test/foo/a.js", "test/foo/bar/bar.js"},
		},
		{
			name:  "brace alternation",
			input: []string{"./test/**/*.{js,txt}"},
			expected: []string{
				"test/a.txt",
				"test/b.js",
				"test/foo/a.js",
				"test/foo/b.txt",
				"test/foo/bar/bar.js",
			},
		},
		{
			name:     "multiple overlapping inputs deduplicated",
			input:    []string{"./test/a.txt", "./test/*.txt", "./test/**/*.txt"},
			expected: []string{"test/a.txt", "test/foo/b.txt"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := setupStandardFixtures(t)
			t.Chdir(root)

			outPath := filepath.Join(t.TempDir(), "out.zip")
			p := New(Config{Input: tc.input, Output: outPath}, discardLogger())
			if err := p.Exec(context.Background()); err != nil {
				t.Fatalf("Exec() unexpected error: %v", err)
			}

			entries := readZipEntries(t, outPath)
			got := sortedKeys(entries)
			slices.Sort(tc.expected)
			if !reflect.DeepEqual(got, tc.expected) {
				t.Fatalf("entries mismatch:\n got: %v\nwant: %v", got, tc.expected)
			}

			for name, info := range entries {
				diskBytes, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
				if err != nil {
					t.Fatalf("read disk file %q: %v", name, err)
				}
				if info.Content != string(diskBytes) {
					t.Errorf("content mismatch for %q: got %q, want %q", name, info.Content, string(diskBytes))
				}
			}
		})
	}
}

// Regression test for issue #6 (nested output directory tree).
func TestPluginExec_NestedSiteOutput(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	base := "test-output/output-9071a1942d0d334aa224a1370d98e18015782d6f"
	expected := []string{
		base + "/404.html",
		base + "/begriffe.html",
		base + "/datenschutz.html",
		base + "/feed_rss_created.xml",
		base + "/feed_rss_updated.xml",
		base + "/impressum.html",
		base + "/index.html",
		base + "/rechtsformen/index.html",
		base + "/rechtsformen/test/1.html",
		base + "/rechtsformen/test/2.html",
		base + "/rechtsformen/test/3.html",
		base + "/rechtsformen/test/index.html",
		base + "/search/search_index.js",
		base + "/search/search_index.json",
		base + "/sitemap.xml",
		base + "/sitemap.xml.gz",
	}
	for _, rel := range expected {
		writeFixtureFile(t, filepath.Join(root, rel), "content:"+rel, 0o644)
	}

	outPath := filepath.Join(t.TempDir(), "nested/subdir/site.zip")
	p := New(Config{Input: []string{base}, Output: outPath}, discardLogger())
	if err := p.Exec(context.Background()); err != nil {
		t.Fatalf("Exec() error: %v", err)
	}

	entries := readZipEntries(t, outPath)
	slices.Sort(expected)
	if got := sortedKeys(entries); !reflect.DeepEqual(got, expected) {
		t.Fatalf("entries mismatch:\n got: %v\nwant: %v", got, expected)
	}
}

func TestPluginExec_PreservesMetadata(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	scriptPath := filepath.Join(root, "bin/run.sh")
	writeFixtureFile(t, scriptPath, "#!/bin/sh\necho hi\n", 0o755)

	wantModTime := time.Date(2025, 6, 15, 10, 30, 0, 0, time.UTC)
	if err := os.Chtimes(scriptPath, wantModTime, wantModTime); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	outPath := filepath.Join(t.TempDir(), "meta.zip")
	p := New(Config{Input: []string{"bin/run.sh"}, Output: outPath}, discardLogger())
	if err := p.Exec(context.Background()); err != nil {
		t.Fatalf("Exec() error: %v", err)
	}

	entries := readZipEntries(t, outPath)
	entry, ok := entries["bin/run.sh"]
	if !ok {
		t.Fatalf("missing bin/run.sh in archive")
	}

	if runtime.GOOS != "windows" && entry.Mode.Perm()&0o111 == 0 {
		t.Errorf("expected executable permission to be preserved, got %v", entry.Mode.Perm())
	}

	// ZIP DOS timestamp precision is 2 seconds.
	if diff := entry.ModTime.Sub(wantModTime).Abs(); diff > 2*time.Second {
		t.Errorf("modtime mismatch: got %v, want %v", entry.ModTime, wantModTime)
	}
}

func TestPluginExec_ExcludesPreexistingOutputFile(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	writeFixtureFile(t, filepath.Join(root, "a.txt"), "hello", 0o644)
	// Pre-create output file in the matched directory to simulate re-runs.
	writeFixtureFile(t, filepath.Join(root, "release.zip"), "stale-zip-content", 0o644)

	p := New(Config{Input: []string{"."}, Output: "release.zip"}, discardLogger())
	if err := p.Exec(context.Background()); err != nil {
		t.Fatalf("Exec() error: %v", err)
	}

	entries := readZipEntries(t, filepath.Join(root, "release.zip"))
	if got := sortedKeys(entries); !reflect.DeepEqual(got, []string{"a.txt"}) {
		t.Fatalf("expected only [a.txt], got %v", got)
	}
}

func TestPluginExec_LiteralMetacharactersInPath(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	writeFixtureFile(t, filepath.Join(root, "[dir]/file[1].txt"), "special", 0o644)

	outPath := filepath.Join(t.TempDir(), "special.zip")
	p := New(Config{Input: []string{"[dir]"}, Output: outPath}, discardLogger())
	if err := p.Exec(context.Background()); err != nil {
		t.Fatalf("Exec() error: %v", err)
	}

	entries := readZipEntries(t, outPath)
	if got := sortedKeys(entries); !reflect.DeepEqual(got, []string{"[dir]/file[1].txt"}) {
		t.Fatalf("got %v, want [[dir]/file[1].txt]", got)
	}
}

func TestPluginExec_Symlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on windows")
	}

	t.Run("includes symlink to file and skips symlink to directory", func(t *testing.T) {
		root := t.TempDir()
		t.Chdir(root)

		writeFixtureFile(t, filepath.Join(root, "target.txt"), "linked content", 0o644)
		writeFixtureFile(t, filepath.Join(root, "pkg/real.txt"), "real content", 0o644)

		if err := os.Symlink(filepath.Join(root, "target.txt"), filepath.Join(root, "pkg/link.txt")); err != nil {
			t.Fatalf("create file symlink: %v", err)
		}
		if err := os.Symlink(filepath.Join(root, "pkg"), filepath.Join(root, "pkg/loop")); err != nil {
			t.Fatalf("create dir symlink: %v", err)
		}

		outPath := filepath.Join(t.TempDir(), "sym.zip")
		p := New(Config{Input: []string{"pkg"}, Output: outPath}, discardLogger())
		if err := p.Exec(context.Background()); err != nil {
			t.Fatalf("Exec() error: %v", err)
		}

		entries := readZipEntries(t, outPath)
		want := []string{"pkg/link.txt", "pkg/real.txt"}
		if got := sortedKeys(entries); !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
		if entries["pkg/link.txt"].Content != "linked content" {
			t.Errorf("symlink content mismatch: %q", entries["pkg/link.txt"].Content)
		}
	})

	t.Run("errors on broken symlink", func(t *testing.T) {
		root := t.TempDir()
		t.Chdir(root)

		if err := os.MkdirAll(filepath.Join(root, "pkg"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/nonexistent/target", filepath.Join(root, "pkg/broken.txt")); err != nil {
			t.Fatal(err)
		}

		outPath := filepath.Join(t.TempDir(), "broken.zip")
		p := New(Config{Input: []string{"pkg"}, Output: outPath}, discardLogger())
		err := p.Exec(context.Background())
		if err == nil || !strings.Contains(err.Error(), "broken symlink") {
			t.Fatalf("expected broken symlink error, got: %v", err)
		}
	})
}

func TestPluginExec_AbsolutePathSanitized(t *testing.T) {
	root := t.TempDir()
	absFile := filepath.Join(root, "data.txt")
	writeFixtureFile(t, absFile, "abs-content", 0o644)

	outPath := filepath.Join(t.TempDir(), "abs.zip")
	p := New(Config{Input: []string{absFile}, Output: outPath}, discardLogger())
	if err := p.Exec(context.Background()); err != nil {
		t.Fatalf("Exec() error: %v", err)
	}

	entries := readZipEntries(t, outPath)
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	for name, info := range entries {
		if strings.HasPrefix(name, "/") || strings.Contains(name, "..") {
			t.Errorf("unsafe zip entry name: %q", name)
		}
		if info.Content != "abs-content" {
			t.Errorf("unexpected content: %q", info.Content)
		}
	}
}

func TestPluginExec_ValidationAndErrors(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	writeFixtureFile(t, filepath.Join(root, "a.txt"), "hello", 0o644)

	tests := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{
			name:    "empty input",
			cfg:     Config{Input: nil, Output: "out.zip"},
			wantErr: "input is required",
		},
		{
			name:    "whitespace-only input",
			cfg:     Config{Input: []string{"   "}, Output: "out.zip"},
			wantErr: "input is required",
		},
		{
			name:    "empty output",
			cfg:     Config{Input: []string{"a.txt"}, Output: ""},
			wantErr: "output is required",
		},
		{
			name:    "output is existing directory",
			cfg:     Config{Input: []string{"a.txt"}, Output: root},
			wantErr: "existing directory",
		},
		{
			name:    "no matched files",
			cfg:     Config{Input: []string{"does-not-exist/*.txt"}, Output: filepath.Join(t.TempDir(), "empty.zip")},
			wantErr: "no files matched",
		},
		{
			name:    "invalid glob pattern",
			cfg:     Config{Input: []string{"[unclosed"}, Output: filepath.Join(t.TempDir(), "bad.zip")},
			wantErr: "glob pattern",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := New(tc.cfg, discardLogger())
			err := p.Exec(context.Background())
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
			}
		})
	}
}

func TestPluginExec_ContextCancellationCleansTempFiles(t *testing.T) {
	root := setupStandardFixtures(t)
	t.Chdir(root)

	outDir := t.TempDir()
	outPath := filepath.Join(outDir, "canceled.zip")

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	p := New(Config{Input: []string{"./test"}, Output: outPath}, discardLogger())
	err := p.Exec(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got: %v", err)
	}

	remaining, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatalf("readdir %q: %v", outDir, err)
	}
	if len(remaining) != 0 {
		t.Fatalf("expected no leftover files after cancellation, found %d", len(remaining))
	}
}

func TestSanitizeArchivePath(t *testing.T) {
	tests := []struct {
		input        string
		want         string
		wantModified bool
		wantErr      bool
	}{
		{input: "./test/a.txt", want: "test/a.txt", wantModified: false},
		{input: "test/a.txt", want: "test/a.txt", wantModified: false},
		{input: "/app/a.txt", want: "app/a.txt", wantModified: true},
		{input: "../../secret/a.txt", want: "secret/a.txt", wantModified: true},
		{input: ".", wantErr: true},
		{input: "..", wantErr: true},
		{input: "/", wantErr: true},
	}

	for _, tc := range tests {
		got, modified, err := sanitizeArchivePath(tc.input)
		if tc.wantErr {
			if err == nil {
				t.Errorf("sanitizeArchivePath(%q): expected error, got %q", tc.input, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("sanitizeArchivePath(%q): unexpected error: %v", tc.input, err)
			continue
		}
		if got != tc.want || modified != tc.wantModified {
			t.Errorf("sanitizeArchivePath(%q) = (%q, %v), want (%q, %v)", tc.input, got, modified, tc.want, tc.wantModified)
		}
	}
}
