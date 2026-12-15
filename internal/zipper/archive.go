package zipper

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/klauspost/compress/zip"
)

// CreateArchive writes all entries into a ZIP file at outputPath atomically.
// Parent directories are created as needed. On any error, no partial archive is
// left behind at outputPath.
func CreateArchive(ctx context.Context, outputPath string, entries []Entry, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	outDir := filepath.Dir(outputPath)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create output directory %q: %w", outDir, err)
	}

	tmpFile, err := os.CreateTemp(outDir, ".drone-zip-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary archive in %q: %w", outDir, err)
	}
	tmpPath := tmpFile.Name()

	committed := false
	fileClosed := false
	defer func() {
		if !fileClosed {
			_ = tmpFile.Close()
		}
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	zw := zip.NewWriter(tmpFile)

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		size, err := addEntry(ctx, zw, entry)
		if err != nil {
			return fmt.Errorf("archive %q: %w", entry.SourcePath, err)
		}
		logger.Info("archived file", "source", entry.SourcePath, "entry", entry.ArchivePath, "bytes", size)
	}

	if err := zw.Close(); err != nil {
		return fmt.Errorf("finalize zip archive: %w", err)
	}

	fileClosed = true
	if err := tmpFile.Close(); err != nil {
		return fmt.Errorf("close archive file: %w", err)
	}

	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return fmt.Errorf("set archive permissions: %w", err)
	}

	if err := os.Rename(tmpPath, outputPath); err != nil {
		return fmt.Errorf("move archive to %q: %w", outputPath, err)
	}

	committed = true
	return nil
}

func addEntry(ctx context.Context, zw *zip.Writer, entry Entry) (int64, error) {
	src, err := os.Open(entry.SourcePath)
	if err != nil {
		return 0, fmt.Errorf("open source: %w", err)
	}
	defer func() {
		_ = src.Close()
	}()

	info, err := src.Stat()
	if err != nil {
		return 0, fmt.Errorf("stat source: %w", err)
	}

	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return 0, fmt.Errorf("create zip header: %w", err)
	}
	header.Name = entry.ArchivePath
	header.Method = zip.Deflate

	dst, err := zw.CreateHeader(header)
	if err != nil {
		return 0, fmt.Errorf("write zip header: %w", err)
	}

	n, err := io.Copy(dst, contextReader{ctx: ctx, r: src})
	if err != nil {
		return 0, fmt.Errorf("copy file data: %w", err)
	}

	return n, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (cr contextReader) Read(p []byte) (int, error) {
	if err := cr.ctx.Err(); err != nil {
		return 0, err
	}
	return cr.r.Read(p)
}
