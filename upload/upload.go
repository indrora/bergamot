// Package upload implements the upload pipeline: size cap, MIME sniffing,
// hash blocklist, external filter script, metadata stripping and storage.
package upload

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/indrora/bergamot/config"
	"github.com/indrora/bergamot/store"
)

// Rejected is returned when a file fails a policy check. The message is
// safe to show to the poster.
type Rejected struct{ Reason string }

func (r *Rejected) Error() string { return "upload rejected: " + r.Reason }

// Blocklist is the subset of the store the pipeline needs.
type Blocklist interface {
	IsHashBlocked(hash string) (bool, error)
}

// Pipeline processes uploads into dir.
type Pipeline struct {
	Dir    string
	Blocks Blocklist
	Logf   func(format string, args ...any)
}

// extByMIME maps sniffed types to a storage extension.
var extByMIME = map[string]string{
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/gif":       ".gif",
	"image/webp":      ".webp",
	"image/bmp":       ".bmp",
	"video/webm":      ".webm",
	"video/mp4":       ".mp4",
	"audio/mpeg":      ".mp3",
	"audio/ogg":       ".ogg",
	"audio/wave":      ".wav",
	"application/pdf": ".pdf",
	"application/zip": ".zip",
	"text/plain":      ".txt",
}

// Path returns the on-disk path for an upload.
func (p *Pipeline) Path(u *store.Upload) string {
	if u == nil {
		return ""
	}
	return filepath.Join(p.Dir, u.UUID+u.Ext)
}

// Remove deletes an upload's file. Missing files are not an error.
func (p *Pipeline) Remove(u *store.Upload) error {
	if u == nil {
		return nil
	}
	err := os.Remove(p.Path(u))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Process runs the pipeline on a submitted file and stores it. On any
// error the temp file is cleaned up. Policy failures return *Rejected.
func (p *Pipeline) Process(cfg *config.Uploads, board *config.Board, fh *multipart.FileHeader) (*store.Upload, error) {
	if p == nil || cfg == nil || fh == nil {
		return nil, errors.New("upload: bad arguments")
	}
	if fh.Size > cfg.MaxSize {
		return nil, &Rejected{fmt.Sprintf("file is larger than %d bytes", cfg.MaxSize)}
	}
	if fh.Size == 0 {
		return nil, &Rejected{"file is empty"}
	}
	src, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer src.Close()

	if err := os.MkdirAll(p.Dir, 0o755); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(p.Dir, ".incoming-*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmp.Name()
	// Anything that returns early leaves the temp file; remove it.
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpPath)
		}
	}()

	// Copy with a hard cap so a lying Content-Length cannot exceed MaxSize.
	n, err := io.Copy(tmp, io.LimitReader(src, cfg.MaxSize+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}
	if n > cfg.MaxSize {
		return nil, &Rejected{fmt.Sprintf("file is larger than %d bytes", cfg.MaxSize)}
	}

	mimeType, err := sniff(tmpPath)
	if err != nil {
		return nil, err
	}
	if board != nil && len(board.AllowedMIME) > 0 && !mimeAllowed(mimeType, board.AllowedMIME) {
		return nil, &Rejected{"file type " + mimeType + " is not allowed on this board"}
	}

	if cfg.StripMetadata {
		if err := StripMetadata(tmpPath, mimeType); err != nil {
			// Stripping is best-effort for malformed files; log and keep going.
			if p.Logf != nil {
				p.Logf("metadata strip failed for %s: %v", fh.Filename, err)
			}
		}
	}

	hash, size, err := hashFile(tmpPath)
	if err != nil {
		return nil, err
	}
	if p.Blocks != nil {
		blocked, err := p.Blocks.IsHashBlocked(hash)
		if err != nil {
			return nil, err
		}
		if blocked {
			return nil, &Rejected{"this file is blocked"}
		}
	}

	if cfg.FilterScript != "" {
		if reason, err := runFilter(cfg, tmpPath); err != nil {
			return nil, err
		} else if reason != "" {
			return nil, &Rejected{reason}
		}
	}

	u := &store.Upload{
		UUID: uuid.NewString(),
		Ext:  extFor(mimeType, fh.Filename),
		Name: SanitizeName(fh.Filename),
		MIME: mimeType,
		Size: size,
		Hash: hash,
	}
	if err := os.Rename(tmpPath, p.Path(u)); err != nil {
		return nil, err
	}
	ok = true
	return u, nil
}

// sniff detects the MIME type from content, not the client's claim.
func sniff(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]byte, 512)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", err
	}
	ct := http.DetectContentType(buf[:n])
	// Drop parameters such as "; charset=utf-8".
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	return ct, nil
}

func mimeAllowed(mt string, allowed []string) bool {
	for _, a := range allowed {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		if strings.HasSuffix(a, "/*") {
			if strings.HasPrefix(mt, strings.TrimSuffix(a, "*")) {
				return true
			}
			continue
		}
		if strings.EqualFold(a, mt) {
			return true
		}
	}
	return false
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// runFilter executes the configured script. A non-empty reason means the
// file was rejected; err means the script could not be run.
func runFilter(cfg *config.Uploads, path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cfg.FilterTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cfg.FilterScript, path)
	out, err := cmd.Output()
	if err == nil {
		return "", nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("filter script timed out after %s", cfg.FilterTimeout)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		reason := strings.TrimSpace(string(out))
		if reason == "" {
			reason = "rejected by upload filter"
		}
		// Keep the poster-visible reason short and single-line.
		if i := strings.IndexByte(reason, '\n'); i >= 0 {
			reason = reason[:i]
		}
		if len(reason) > 200 {
			reason = reason[:200]
		}
		return reason, nil
	}
	return "", fmt.Errorf("filter script: %w", err)
}

// extFor picks a storage extension from the sniffed MIME, falling back to
// a sanitized extension from the original name.
func extFor(mimeType, name string) string {
	if e, ok := extByMIME[mimeType]; ok {
		return e
	}
	ext := strings.ToLower(filepath.Ext(name))
	if len(ext) < 2 || len(ext) > 8 {
		return ""
	}
	for _, r := range ext[1:] {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			return ""
		}
	}
	return ext
}

// SanitizeName reduces a client filename to something safe to store and
// echo back in a header.
func SanitizeName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	var b strings.Builder
	for _, r := range name {
		switch {
		case r == '"' || r == '\\' || r < 0x20 || r == 0x7f:
			b.WriteRune('_')
		case unicode.IsPrint(r):
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." {
		out = "file"
	}
	if len(out) > 120 {
		out = out[len(out)-120:]
	}
	return out
}
