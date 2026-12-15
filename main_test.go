package main

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func mapEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestSplitPatterns(t *testing.T) {
	tests := []struct {
		raw  string
		want []string
	}{
		{raw: "a.txt", want: []string{"a.txt"}},
		{raw: "a.txt, b.js , ./dir", want: []string{"a.txt", "b.js", "./dir"}},
		{raw: "test/*.{js,txt},a.txt", want: []string{"test/*.{js,txt}", "a.txt"}},
		{raw: "a\\,b.txt,c.txt", want: []string{"a\\,b.txt", "c.txt"}},
		{raw: `["a.txt","a/**/*.{js,css}"]`, want: []string{"a.txt", "a/**/*.{js,css}"}},
		{raw: `["a.txt", " b.js ", ""]`, want: []string{"a.txt", "b.js"}},
		{raw: `[]`, want: nil},
		{raw: `[ab]`, want: []string{"[ab]"}},
		{raw: `a.txt,"a/**/*.{js,css}",b.txt`, want: []string{"a.txt", "a/**/*.{js,css}", "b.txt"}},
		{raw: `"a,b.txt","c""d.txt"`, want: []string{"a,b.txt", `c"d.txt`}},
		{raw: " , , ", want: nil},
	}

	for _, tc := range tests {
		got := splitPatterns(tc.raw)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("splitPatterns(%q) = %#v, want %#v", tc.raw, got, tc.want)
		}
	}
}

func TestParseConfig_Precedence(t *testing.T) {
	t.Run("PLUGIN env takes precedence over ZIP env", func(t *testing.T) {
		var stderr bytes.Buffer
		cfg, showVer, err := parseConfig(nil, mapEnv(map[string]string{
			"PLUGIN_INPUT":  "a.txt, b/*.{js,ts}",
			"ZIP_INPUT":     "ignored.txt",
			"PLUGIN_OUTPUT": "plugin.zip",
			"ZIP_OUTPUT":    "ignored.zip",
		}), &stderr)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if showVer {
			t.Fatalf("unexpected showVersion=true")
		}
		if !reflect.DeepEqual(cfg.Input, []string{"a.txt", "b/*.{js,ts}"}) {
			t.Errorf("Input = %#v", cfg.Input)
		}
		if cfg.Output != "plugin.zip" {
			t.Errorf("Output = %q, want plugin.zip", cfg.Output)
		}
	})

	t.Run("ZIP env fallback when PLUGIN env unset", func(t *testing.T) {
		var stderr bytes.Buffer
		cfg, _, err := parseConfig(nil, mapEnv(map[string]string{
			"ZIP_INPUT":  "foo.txt",
			"ZIP_OUTPUT": "zip.zip",
		}), &stderr)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !reflect.DeepEqual(cfg.Input, []string{"foo.txt"}) || cfg.Output != "zip.zip" {
			t.Errorf("unexpected config: %+v", cfg)
		}
	})

	t.Run("CLI flags override environment variables", func(t *testing.T) {
		var stderr bytes.Buffer
		cfg, _, err := parseConfig(
			[]string{"--input", "cli1.txt", "--input", "cli2.txt,cli3.txt", "--output", "cli.zip"},
			mapEnv(map[string]string{
				"PLUGIN_INPUT":  "env.txt",
				"PLUGIN_OUTPUT": "env.zip",
			}),
			&stderr,
		)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{"cli1.txt", "cli2.txt", "cli3.txt"}
		if !reflect.DeepEqual(cfg.Input, want) {
			t.Errorf("Input = %#v, want %#v", cfg.Input, want)
		}
		if cfg.Output != "cli.zip" {
			t.Errorf("Output = %q, want cli.zip", cfg.Output)
		}
	})

	t.Run("rejects unexpected positional arguments", func(t *testing.T) {
		var stderr bytes.Buffer
		_, _, err := parseConfig([]string{"extra-arg"}, mapEnv(nil), &stderr)
		if err == nil || !strings.Contains(err.Error(), "unexpected positional arguments") {
			t.Fatalf("expected positional args error, got: %v", err)
		}
	})
}

func TestRun_VersionAndHelp(t *testing.T) {
	for _, flagArg := range []string{"--version", "-v"} {
		t.Run(flagArg, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if err := run(context.Background(), []string{flagArg}, mapEnv(nil), &stdout, &stderr); err != nil {
				t.Fatalf("run(%s) error: %v", flagArg, err)
			}
			if !strings.Contains(stdout.String(), "drone-zip version ") {
				t.Errorf("unexpected version output: %q", stdout.String())
			}
		})
	}

	t.Run("--help", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		if err := run(context.Background(), []string{"--help"}, mapEnv(nil), &stdout, &stderr); err != nil {
			t.Fatalf("run(--help) error: %v", err)
		}
		if !strings.Contains(stderr.String(), "-input") || !strings.Contains(stderr.String(), "-output") {
			t.Errorf("expected help text with flags, got: %q", stderr.String())
		}
	})
}

func TestRun_EndToEndWithEnv(t *testing.T) {
	cases := []struct {
		name        string
		pluginInput string
	}{
		{
			name:        "comma separated brace pattern",
			pluginInput: "dist/*.{js,css}",
		},
		{
			name:        "json array with brace pattern",
			pluginInput: `["dist/*.{js,css}","README.md"]`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)

			if err := os.MkdirAll(filepath.Join(root, "dist"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "dist/app.js"), []byte("console.log('ok');"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "dist/app.css"), []byte("body{}"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# readme"), 0o644); err != nil {
				t.Fatal(err)
			}

			outZip := filepath.Join(t.TempDir(), "bundle.zip")
			var stdout, stderr bytes.Buffer
			err := run(
				context.Background(),
				nil,
				mapEnv(map[string]string{
					"PLUGIN_INPUT":  tc.pluginInput,
					"PLUGIN_OUTPUT": outZip,
				}),
				&stdout,
				&stderr,
			)
			if err != nil {
				t.Fatalf("run() error: %v\nstderr: %s", err, stderr.String())
			}

			zr, err := zip.OpenReader(outZip)
			if err != nil {
				t.Fatalf("open output zip: %v", err)
			}
			defer func() { _ = zr.Close() }()

			wantCount := 2
			if strings.Contains(tc.pluginInput, "README.md") {
				wantCount = 3
			}
			if len(zr.File) != wantCount {
				t.Fatalf("expected %d files in zip, got %d", wantCount, len(zr.File))
			}
		})
	}
}
