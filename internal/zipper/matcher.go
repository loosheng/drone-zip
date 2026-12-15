package zipper

import (
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// Entry maps a source file on disk to its normalized relative path inside the ZIP archive.
type Entry struct {
	SourcePath  string
	ArchivePath string
}

// MatchFiles resolves input file paths, directories, and glob patterns into a
// deterministic, deduplicated list of archive entries. If outputPath is non-empty,
// any matched file resolving to outputPath is excluded to prevent self-archiving.
func MatchFiles(patterns []string, outputPath string, logger *slog.Logger) ([]Entry, error) {
	if logger == nil {
		logger = slog.Default()
	}

	var absOutput string
	if outputPath != "" {
		var err error
		absOutput, err = filepath.Abs(outputPath)
		if err != nil {
			return nil, fmt.Errorf("resolve output path %q: %w", outputPath, err)
		}
	}

	seenAbs := make(map[string]struct{})
	seenArchive := make(map[string]string)
	var entries []Entry

	for _, rawPattern := range patterns {
		pattern := strings.TrimSpace(rawPattern)
		if pattern == "" {
			continue
		}

		matched, err := expandPattern(pattern, logger)
		if err != nil {
			return nil, err
		}

		if len(matched) == 0 {
			logger.Warn("input pattern matched no files", "pattern", pattern)
			continue
		}

		for _, filePath := range matched {
			absFile, err := filepath.Abs(filePath)
			if err != nil {
				return nil, fmt.Errorf("resolve matched path %q: %w", filePath, err)
			}

			if absOutput != "" && absFile == absOutput {
				logger.Info("skipping output file from archive", "path", filePath)
				continue
			}

			if _, dup := seenAbs[absFile]; dup {
				continue
			}

			archivePath, modified, err := sanitizeArchivePath(filePath)
			if err != nil {
				return nil, fmt.Errorf("invalid archive path for %q: %w", filePath, err)
			}
			if modified {
				logger.Warn("sanitized archive entry path", "source", filePath, "entry", archivePath)
			}

			if prevSource, conflict := seenArchive[archivePath]; conflict {
				return nil, fmt.Errorf("duplicate archive entry %q from %q and %q", archivePath, prevSource, filePath)
			}

			seenAbs[absFile] = struct{}{}
			seenArchive[archivePath] = filePath
			entries = append(entries, Entry{
				SourcePath:  filePath,
				ArchivePath: archivePath,
			})
		}
	}

	slices.SortFunc(entries, func(a, b Entry) int {
		return strings.Compare(a.ArchivePath, b.ArchivePath)
	})

	return entries, nil
}

func expandPattern(pattern string, logger *slog.Logger) ([]string, error) {
	info, err := os.Stat(pattern)
	if err == nil {
		clean := filepath.Clean(pattern)
		if info.IsDir() {
			return walkDirectory(clean, logger)
		}
		if info.Mode().IsRegular() {
			return []string{clean}, nil
		}
		logger.Warn("skipping non-regular file", "path", clean, "mode", info.Mode().String())
		return nil, nil
	}

	// If pattern is a broken symlink (Lstat succeeds while Stat failed), report it clearly.
	if linfo, lerr := os.Lstat(pattern); lerr == nil && linfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("broken symlink %q: %w", pattern, err)
	}

	matches, err := doublestar.FilepathGlob(
		pattern,
		doublestar.WithFilesOnly(),
		doublestar.WithFailOnIOErrors(),
	)
	if err != nil {
		return nil, fmt.Errorf("glob pattern %q: %w", pattern, err)
	}

	var files []string
	for _, match := range matches {
		mInfo, statErr := os.Stat(match)
		if statErr != nil {
			return nil, fmt.Errorf("stat matched path %q: %w", match, statErr)
		}
		if mInfo.Mode().IsRegular() {
			files = append(files, filepath.Clean(match))
		} else {
			logger.Warn("skipping non-regular file", "path", match, "mode", mInfo.Mode().String())
		}
	}

	return files, nil
}

func walkDirectory(root string, logger *slog.Logger) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}

		if d.Type()&os.ModeSymlink != 0 {
			info, err := os.Stat(p)
			if err != nil {
				return fmt.Errorf("broken symlink %q: %w", p, err)
			}
			if info.IsDir() {
				logger.Warn("skipping symlink to directory", "path", p)
				return nil
			}
			if !info.Mode().IsRegular() {
				logger.Warn("skipping symlink to non-regular file", "path", p, "mode", info.Mode().String())
				return nil
			}
			files = append(files, filepath.Clean(p))
			return nil
		}

		if !d.Type().IsRegular() {
			logger.Warn("skipping non-regular file", "path", p, "mode", d.Type().String())
			return nil
		}

		files = append(files, filepath.Clean(p))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk directory %q: %w", root, err)
	}
	return files, nil
}

// sanitizeArchivePath converts an OS file path into a safe, relative, slash-separated
// ZIP entry name without leading slashes, drive letters, or parent traversal segments.
func sanitizeArchivePath(filePath string) (string, bool, error) {
	cleaned := filepath.Clean(filePath)
	originalSlashed := filepath.ToSlash(cleaned)

	p := cleaned
	if vol := filepath.VolumeName(p); vol != "" {
		p = strings.TrimPrefix(p, vol)
	}
	p = filepath.ToSlash(p)
	p = strings.TrimLeft(p, "/")

	for strings.HasPrefix(p, "../") {
		p = strings.TrimPrefix(p, "../")
	}
	p = strings.TrimLeft(p, "/")

	if p == "" || p == "." || p == ".." {
		return "", false, fmt.Errorf("path resolves to empty archive name")
	}

	return p, p != originalSlashed, nil
}
