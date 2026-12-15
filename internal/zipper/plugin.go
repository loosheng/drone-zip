package zipper

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
)

// Config holds the runtime parameters for the ZIP plugin.
type Config struct {
	Input  []string
	Output string
}

// Plugin executes file matching and ZIP archive creation.
type Plugin struct {
	Config Config
	Logger *slog.Logger
}

// New constructs a Plugin with the given configuration and logger.
func New(cfg Config, logger *slog.Logger) *Plugin {
	if logger == nil {
		logger = slog.Default()
	}
	return &Plugin{
		Config: cfg,
		Logger: logger,
	}
}

// Validate checks that the plugin configuration is usable before doing filesystem work.
func (p *Plugin) Validate() error {
	var cleanedInputs []string
	for _, in := range p.Config.Input {
		if trimmed := strings.TrimSpace(in); trimmed != "" {
			cleanedInputs = append(cleanedInputs, trimmed)
		}
	}
	if len(cleanedInputs) == 0 {
		return errors.New("input is required: specify at least one file, directory, or glob pattern")
	}

	output := strings.TrimSpace(p.Config.Output)
	if output == "" {
		return errors.New("output is required: specify the destination zip file path")
	}

	if info, err := os.Stat(output); err == nil && info.IsDir() {
		return fmt.Errorf("output path %q is an existing directory", output)
	}

	return nil
}

// Exec resolves all input patterns and creates the output ZIP archive.
func (p *Plugin) Exec(ctx context.Context) error {
	logger := p.Logger
	if logger == nil {
		logger = slog.Default()
	}

	if err := p.Validate(); err != nil {
		return err
	}

	output := strings.TrimSpace(p.Config.Output)

	entries, err := MatchFiles(p.Config.Input, output, logger)
	if err != nil {
		return err
	}

	if len(entries) == 0 {
		return fmt.Errorf("no files matched input patterns: %v", p.Config.Input)
	}

	if err := CreateArchive(ctx, output, entries, logger); err != nil {
		return err
	}

	logger.Info("archive created successfully", "output", output, "files", len(entries))
	return nil
}
