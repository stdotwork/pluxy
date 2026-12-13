package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var releaseVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

const noticesFile = "THIRD_PARTY_NOTICES.md"

func coreArchiveName(version, platform string) string {
	return "pluxy-" + version + "-" + strings.ReplaceAll(platform, "/", "-") + ".tar.gz"
}

func writeCoreArchive(root, out, platform, version string, stdout io.Writer) error {
	goos, _, _ := strings.Cut(platform, "/")
	program := "pluxy"
	if goos == "windows" {
		program += ".exe"
	}
	top := strings.TrimSuffix(coreArchiveName(version, platform), ".tar.gz")
	body, err := os.ReadFile(filepath.Join(out, program))
	if err != nil {
		return err
	}
	entries := []archiveEntry{{name: top + "/" + program, mode: 0o755, body: body}}
	bundled := filepath.Join(out, "bundled")
	err = filepath.WalkDir(bundled, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%s is not a regular file", p)
		}
		rel, err := filepath.Rel(out, p)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		entries = append(entries, archiveEntry{name: top + "/" + filepath.ToSlash(rel), mode: 0o644, body: content})
		return nil
	})
	if err != nil {
		return err
	}
	notices, err := os.ReadFile(filepath.Join(root, "..", noticesFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil {
		entries = append(entries, archiveEntry{name: top + "/" + noticesFile, mode: 0o644, body: notices})
	}
	slices.SortFunc(entries, func(a, b archiveEntry) int { return strings.Compare(a.name, b.name) })

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.ModTime = time.Unix(0, 0)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		header := &tar.Header{Name: path.Clean(entry.name), Mode: entry.mode, Size: int64(len(entry.body)), Typeflag: tar.TypeReg, ModTime: time.Unix(0, 0)}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if _, err := tw.Write(entry.body); err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	archive := filepath.Join(out, coreArchiveName(version, platform))
	if err := os.WriteFile(archive, buf.Bytes(), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "wrote %s with %d files\n", archive, len(entries))
	return nil
}
