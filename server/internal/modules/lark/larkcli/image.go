package larkcli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// DownloadImage delegates authorization to the CLI and never returns its command output.
// The private temporary file is removed on every outcome; callers cache only validated bytes.
func (r *Runner) DownloadImage(ctx context.Context, message, key string, limit int64) ([]byte, error) {
	if !resourceID(message, "om_") || !resourceID(key, "img_") || limit <= 0 {
		return nil, errors.New("invalid image resource")
	}
	dir, err := os.MkdirTemp("", "persona-message-image-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "image.png")
	_, err = r.Run(ctx, "im", "+messages-resources-download", "--message-id", message, "--file-key", key, "--type", "image", "--output", path)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("image unavailable or too large")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) == 0 || int64(len(data)) > limit {
		return nil, errors.New("image unavailable or too large")
	}
	return data, nil
}

func resourceID(value, prefix string) bool {
	if len(value) <= len(prefix) || len(value) > 256 || value[:len(prefix)] != prefix {
		return false
	}
	for _, c := range value[len(prefix):] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
