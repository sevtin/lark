// Copyright (c) 2015-present Mattermost, Inc. All Rights Reserved.
// See LICENSE.txt for license information.

package utils

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	DirectoryMode            os.FileMode = 0755
	FileMode                 os.FileMode = 0644
	copyDirectoryOwnerAccess             = 0700
)

// CopyFile copies a regular file, replacing the contents and permissions of dst.
func CopyFile(src, dst string) (err error) {
	sourceInfo, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !sourceInfo.Mode().IsRegular() {
		return errors.New("source must be a regular file")
	}
	input, err := os.Open(src)
	if err != nil {
		return err
	}
	defer input.Close()
	sourceInfo, err = input.Stat()
	if err != nil {
		return err
	}
	if !sourceInfo.Mode().IsRegular() {
		return errors.New("source must be a regular file")
	}

	if err := os.MkdirAll(filepath.Dir(dst), os.ModePerm); err != nil {
		return err
	}
	if target, err := os.Stat(dst); err == nil {
		if !target.Mode().IsRegular() {
			return errors.New("destination must be a regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	// A destination descriptor is required to compare identities before truncation.
	output, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE, 0666)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := output.Close(); err == nil {
			err = closeErr
		}
	}()
	targetInfo, err := output.Stat()
	if err != nil {
		return err
	}
	if !targetInfo.Mode().IsRegular() {
		return errors.New("destination must be a regular file")
	}
	if os.SameFile(sourceInfo, targetInfo) {
		return errors.New("source and destination are the same file")
	}
	if err := output.Truncate(0); err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		return err
	}
	if err := output.Chmod(sourceInfo.Mode()); err != nil {
		return err
	}
	return output.Sync()
}

// CopyDir copies a tree to a new destination, preserving modes and skipping
// symlink entries. An I/O failure can leave a partially copied destination.
func CopyDir(src string, dst string) error {
	source, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	source, err = filepath.EvalSymlinks(source)
	if err != nil {
		return err
	}
	destination, err := resolveDestination(dst)
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(source, destination)
	if err != nil {
		return err
	}
	if relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return errors.New("destination must be outside source directory")
	}
	sourceInfo, err := os.Stat(source)
	if err != nil {
		return err
	}
	if !sourceInfo.IsDir() {
		return errors.New("source must be a directory")
	}
	if err := os.MkdirAll(filepath.Dir(destination), sourceInfo.Mode()|copyDirectoryOwnerAccess); err != nil {
		return err
	}
	return copyDirectory(source, destination, sourceInfo.Mode())
}

func copyDirectory(source, destination string, mode os.FileMode) error {
	if err := os.Mkdir(destination, mode|copyDirectoryOwnerAccess); err != nil {
		return fmt.Errorf("create copy destination: %w", err)
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		sourcePath := filepath.Join(source, entry.Name())
		targetPath := filepath.Join(destination, entry.Name())
		if entry.IsDir() {
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if err := copyDirectory(sourcePath, targetPath, info.Mode()); err != nil {
				return err
			}
			continue
		}
		if err := CopyFile(sourcePath, targetPath); err != nil {
			return err
		}
	}
	return os.Chmod(destination, mode)
}

// resolveDestination resolves symlinks in the existing part of a destination.
func resolveDestination(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err == nil {
		return resolved, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	parent := filepath.Dir(absolute)
	if parent == absolute {
		return "", err
	}
	resolved, err = resolveDestination(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolved, filepath.Base(absolute)), nil
}

var ErrSizeLimitExceeded = errors.New("size limit exceeded")

// SizeLimitedReader reports ErrSizeLimitExceeded when input exceeds the limit.
type SizeLimitedReader struct {
	reader    io.Reader
	remaining int64
	exceeded  bool
}

func NewSizeLimitedReader(reader io.Reader, maxBytes int64) *SizeLimitedReader {
	return &SizeLimitedReader{reader: reader, remaining: max(maxBytes, 0)}
}

func (r *SizeLimitedReader) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if r.exceeded {
		return 0, ErrSizeLimitExceeded
	}
	// Read one extra byte to distinguish an exact fit from oversized input.
	if int64(len(data)) > r.remaining {
		data = data[:r.remaining+1]
	}
	n, err := r.reader.Read(data)
	if int64(n) > r.remaining {
		n = int(r.remaining)
		r.remaining = 0
		r.exceeded = true
		return n, ErrSizeLimitExceeded
	}
	r.remaining -= int64(n)
	return n, err
}

func Remove(name string) (err error) {
	return os.Remove(name)
}

func PathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

func Mkdir(path string) error {
	return os.MkdirAll(path, DirectoryMode)
}

func WriteFile(filePath string, content []byte, fileMode os.FileMode) error {
	return os.WriteFile(filePath, content, fileMode)
}

func ReadTextFile(filePath string) (string, error) {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	return string(content), nil
}
