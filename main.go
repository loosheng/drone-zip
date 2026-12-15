package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/loosheng/drone-zip/internal/zipper"
)

// version is overridden at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "drone-zip: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) error {
	cfg, showVersion, err := parseConfig(args, getenv, stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if showVersion {
		_, err := fmt.Fprintf(stdout, "drone-zip version %s\n", version)
		return err
	}

	logger := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))

	logger.Info("starting drone-zip",
		"version", version,
		"input", cfg.Input,
		"output", cfg.Output,
	)

	plugin := zipper.New(cfg, logger)
	return plugin.Exec(ctx)
}

func parseConfig(args []string, getenv func(string) string, stderr io.Writer) (zipper.Config, bool, error) {
	fs := flag.NewFlagSet("drone-zip", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		inputFlag   inputListFlag
		outputFlag  string
		showVersion bool
	)

	fs.Var(&inputFlag, "input", "file, directory, or glob pattern to pack; repeatable or comma-separated (env: PLUGIN_INPUT, ZIP_INPUT)")
	fs.StringVar(&outputFlag, "output", "", "output zip file path (env: PLUGIN_OUTPUT, ZIP_OUTPUT)")
	fs.BoolVar(&showVersion, "version", false, "print version and exit")
	fs.BoolVar(&showVersion, "v", false, "print version and exit (shorthand)")

	if err := fs.Parse(args); err != nil {
		return zipper.Config{}, false, err
	}

	if showVersion {
		return zipper.Config{}, true, nil
	}

	if fs.NArg() > 0 {
		return zipper.Config{}, false, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	inputs := inputFlag.values
	if !inputFlag.set {
		if envInput := firstEnv(getenv, "PLUGIN_INPUT", "ZIP_INPUT"); envInput != "" {
			inputs = splitPatterns(envInput)
		}
	}

	output := strings.TrimSpace(outputFlag)
	if output == "" {
		output = strings.TrimSpace(firstEnv(getenv, "PLUGIN_OUTPUT", "ZIP_OUTPUT"))
	}

	return zipper.Config{
		Input:  inputs,
		Output: output,
	}, false, nil
}

func firstEnv(getenv func(string) string, keys ...string) string {
	for _, key := range keys {
		if val := strings.TrimSpace(getenv(key)); val != "" {
			return val
		}
	}
	return ""
}

type inputListFlag struct {
	values []string
	set    bool
}

func (f *inputListFlag) String() string {
	return strings.Join(f.values, ",")
}

func (f *inputListFlag) Set(value string) error {
	f.set = true
	f.values = append(f.values, splitPatterns(value)...)
	return nil
}

// splitPatterns parses a pattern list from CLI flags or CI environment variables.
// It supports:
//   - JSON string arrays (e.g. `["a.txt","a/**/*.{js,css}"]`, used by Woodpecker/Drone
//     when list elements contain commas or complex values)
//   - Comma-separated lists with optional CSV double-quoting (e.g. `a.txt,"b,c.txt"`)
//     and brace-aware splitting (e.g. `a.txt,dist/*.{js,css}`)
func splitPatterns(raw string) []string {
	trimmedRaw := strings.TrimSpace(raw)
	if trimmedRaw == "" {
		return nil
	}

	if strings.HasPrefix(trimmedRaw, "[") && strings.HasSuffix(trimmedRaw, "]") {
		var jsonItems []string
		if err := json.Unmarshal([]byte(trimmedRaw), &jsonItems); err == nil {
			var result []string
			for _, item := range jsonItems {
				if s := strings.TrimSpace(item); s != "" {
					result = append(result, s)
				}
			}
			return result
		}
	}

	var (
		result     []string
		buf        strings.Builder
		braceDepth int
		escaped    bool
		inQuotes   bool
	)

	flush := func() {
		if trimmed := strings.TrimSpace(buf.String()); trimmed != "" {
			result = append(result, trimmed)
		}
		buf.Reset()
	}

	runes := []rune(raw)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if escaped {
			buf.WriteRune(r)
			escaped = false
			continue
		}

		if inQuotes {
			if r == '"' {
				// Handle CSV-style escaped quote ("").
				if i+1 < len(runes) && runes[i+1] == '"' {
					buf.WriteRune('"')
					i++
					continue
				}
				inQuotes = false
				continue
			}
			buf.WriteRune(r)
			continue
		}

		switch r {
		case '\\':
			buf.WriteRune(r)
			escaped = true
		case '"':
			if strings.TrimSpace(buf.String()) == "" {
				buf.Reset()
				inQuotes = true
			} else {
				buf.WriteRune(r)
			}
		case '{':
			braceDepth++
			buf.WriteRune(r)
		case '}':
			if braceDepth > 0 {
				braceDepth--
			}
			buf.WriteRune(r)
		case ',':
			if braceDepth == 0 {
				flush()
			} else {
				buf.WriteRune(r)
			}
		default:
			buf.WriteRune(r)
		}
	}
	flush()

	return result
}
