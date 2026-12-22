package domain

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MediaStorage manages safe server-generated UUID paths under MEDIA_DIR.
// User-supplied filenames are never used for filesystem paths.
type MediaStorage struct {
	Root string
}

func NewMediaStorage(root string) (*MediaStorage, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	s := &MediaStorage{Root: abs}
	if err := s.EnsureDirs(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *MediaStorage) EnsureDirs() error {
	for _, sub := range []string{"originals", "medium", "thumbs", "keyframes", "chunks"} {
		if err := os.MkdirAll(filepath.Join(s.Root, sub), 0o750); err != nil {
			return err
		}
	}
	return nil
}

func (s *MediaStorage) NewRelPath(bucket, ext string) (string, error) {
	cleanExt := strings.ToLower(strings.TrimLeft(strings.TrimSpace(ext), "."))
	if cleanExt == "" || len(cleanExt) > 8 || !isAlnum(cleanExt) {
		cleanExt = "bin"
	}
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(b[:])
	now := time.Now().UTC()
	rel := filepath.ToSlash(filepath.Join(bucket, fmt.Sprintf("%04d", now.Year()), fmt.Sprintf("%02d", now.Month()), id+"."+cleanExt))
	full, err := s.ResolveRel(rel)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		return "", err
	}
	return rel, nil
}

func (s *MediaStorage) ResolveRel(rel string) (string, error) {
	if strings.TrimSpace(rel) == "" {
		return "", errors.New("empty media path")
	}
	cleaned := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(cleaned) || strings.HasPrefix(cleaned, "..") {
		return "", errors.New("invalid relative media path")
	}
	full := filepath.Join(s.Root, cleaned)
	abs, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}
	if abs != s.Root && !strings.HasPrefix(abs, s.Root+string(os.PathSeparator)) {
		return "", errors.New("path escape blocked")
	}
	return abs, nil
}

func (s *MediaStorage) DeleteRel(rel *string) {
	if rel == nil || strings.TrimSpace(*rel) == "" {
		return
	}
	if full, err := s.ResolveRel(*rel); err == nil {
		_ = os.Remove(full)
	}
}

func (s *MediaStorage) ChunkSessionDir(uploadID string) (string, error) {
	if len(uploadID) != 32 || strings.Trim(uploadID, "0123456789abcdef") != "" {
		return "", errors.New("invalid upload_id")
	}
	return s.ResolveRel(filepath.Join("chunks", uploadID))
}

func (s *MediaStorage) CleanupStaleChunks(maxAge time.Duration) {
	if maxAge <= 0 {
		maxAge = 24 * time.Hour
	}
	chunksRoot := filepath.Join(s.Root, "chunks")
	entries, err := os.ReadDir(chunksRoot)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(chunksRoot, e.Name()))
		}
	}
}

func isAlnum(s string) bool {
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}
