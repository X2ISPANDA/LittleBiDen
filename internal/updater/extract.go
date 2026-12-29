package updater

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/vivaui/viva/update"
)

// maxExtractedBytes 限制单个更新包解压后的总大小（2 GiB），防止小压缩包撑满磁盘。
const maxExtractedBytes int64 = 2 << 30

// extractZip 把 archive 解压到 destination：拒绝绝对路径、盘符、包含 ".." 的路径、
// 符号链接、非常规文件与重复条目，规则与 viva update 解压归档时一致。
func extractZip(archive, destination string) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return fmt.Errorf("%w: reading %s: %v", update.ErrManifest, filepath.Base(archive), err)
	}
	defer reader.Close()
	if err := os.MkdirAll(destination, 0o755); err != nil {
		return fmt.Errorf("updater: %w", err)
	}
	seen := make(map[string]bool, len(reader.File))
	var total int64
	for _, entry := range reader.File {
		if entry.Name == "" {
			continue
		}
		if entry.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s is a link", update.ErrUnsafeArchive, entry.Name)
		}
		target, err := archivePath(destination, entry.Name)
		if err != nil {
			return err
		}
		if seen[target] {
			return fmt.Errorf("%w: %s appears twice", update.ErrUnsafeArchive, entry.Name)
		}
		seen[target] = true
		if entry.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return fmt.Errorf("updater: %w", err)
			}
			continue
		}
		if !entry.Mode().IsRegular() {
			return fmt.Errorf("%w: %s is not a regular file", update.ErrUnsafeArchive, entry.Name)
		}
		if err := writeZipFile(target, entry, &total); err != nil {
			return err
		}
	}
	return nil
}

func archivePath(destination, name string) (string, error) {
	relative := filepath.FromSlash(name)
	// Windows 上 "/tmp/x" 或带盘符的路径可能是绝对路径，无论当前平台都拒绝。
	if filepath.IsAbs(relative) || strings.HasPrefix(name, "/") || strings.HasPrefix(name, `\`) || filepath.VolumeName(relative) != "" {
		return "", fmt.Errorf("%w: %s is absolute", update.ErrUnsafeArchive, name)
	}
	clean := filepath.Clean(relative)
	if clean == "." {
		return destination, nil
	}
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %s leaves the archive", update.ErrUnsafeArchive, name)
	}
	target := filepath.Join(destination, clean)
	inside, err := filepath.Rel(destination, target)
	if err != nil || inside == ".." || strings.HasPrefix(inside, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %s leaves the archive", update.ErrUnsafeArchive, name)
	}
	return target, nil
}

func writeZipFile(target string, entry *zip.File, total *int64) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("updater: %w", err)
	}
	source, err := entry.Open()
	if err != nil {
		return fmt.Errorf("updater: %w", err)
	}
	defer source.Close()
	permissions := entry.Mode().Perm() & 0o777
	if permissions == 0 {
		permissions = 0o644
	}
	destination, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, permissions)
	if err != nil {
		return fmt.Errorf("updater: %w", err)
	}
	written, copyErr := io.Copy(destination, io.LimitReader(source, maxExtractedBytes-*total+1))
	closeErr := destination.Close()
	*total += written
	if copyErr != nil {
		return fmt.Errorf("updater: unpacking %s: %w", filepath.Base(target), copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("updater: %w", closeErr)
	}
	if *total > maxExtractedBytes {
		return fmt.Errorf("%w: %s unpacks to more than %d bytes", update.ErrUnsafeArchive, filepath.Base(target), maxExtractedBytes)
	}
	return nil
}
