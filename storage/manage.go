package storage

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/kurin/blazer/b2"
)

type FileInfo struct {
	FileName    string `json:"file_name"`
	DownloadURL string `json:"download_url"`
}

func escapeObjectKey(key string) string {
	parts := strings.Split(key, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func (s *B2Storage) objectURL(bucket *b2.Bucket, key string) string {
	return fmt.Sprintf("https://%s/file/%s/%s", s.BaseUrl, bucket.Name(), escapeObjectKey(key))
}

// resolve maps either a storage key or a friendly B2 URL to its bucket and key.
func (s *B2Storage) resolve(path string) (*b2.Bucket, string, error) {
	for _, bucket := range []*b2.Bucket{s.PublicBucket, s.PrivateBucket} {
		if bucket == nil {
			continue
		}
		prefix := fmt.Sprintf("https://%s/file/%s/", s.BaseUrl, bucket.Name())
		if strings.HasPrefix(path, prefix) {
			key := strings.TrimPrefix(path, prefix)
			if key == "" {
				return nil, "", fmt.Errorf("empty storage key")
			}
			return bucket, key, nil
		}
	}

	// Keys created by this application use these prefixes.
	if strings.HasPrefix(path, "recursos/") {
		if s.PrivateBucket == nil {
			return nil, "", fmt.Errorf("private bucket not initialized")
		}
		return s.PrivateBucket, path, nil
	}
	if s.PublicBucket == nil {
		return nil, "", fmt.Errorf("public bucket not initialized")
	}
	return s.PublicBucket, path, nil
}

func (s *B2Storage) UploadFile(ctx context.Context, key string, r io.Reader) (string, error) {
	obj := s.PublicBucket.Object(key)
	w := obj.NewWriter(ctx)

	if _, err := io.Copy(w, r); err != nil {
		return "", fmt.Errorf("failed to write object: %w", err)
	}
	if err := w.Close(); err != nil {
		return "", fmt.Errorf("failed to close writer: %w", err)
	}

	return s.objectURL(s.PublicBucket, key), nil
}

func (s *B2Storage) UploadPrivateFile(ctx context.Context, key string, r io.Reader) (string, error) {
	obj := s.PrivateBucket.Object(key)
	w := obj.NewWriter(ctx)

	if _, err := io.Copy(w, r); err != nil {
		return "", fmt.Errorf("failed to write object: %w", err)
	}
	if err := w.Close(); err != nil {
		return "", fmt.Errorf("failed to close writer: %w", err)
	}

	return s.objectURL(s.PrivateBucket, key), nil
}

func deleteObject(ctx context.Context, bucket *b2.Bucket, key string) error {
	if bucket == nil {
		return fmt.Errorf("bucket not initialized")
	}
	if err := bucket.Object(key).Delete(ctx); err != nil {
		return fmt.Errorf("failed to delete object %q: %w", key, err)
	}
	return nil
}

func (s *B2Storage) DeleteFile(ctx context.Context, path string) error {
	bucket, key, err := s.resolve(path)
	if err != nil {
		return err
	}
	return deleteObject(ctx, bucket, key)
}

// DeleteFileWithin deletes a key only when it belongs to the expected prefix.
// This prevents a request parameter from turning into an arbitrary B2 delete.
func (s *B2Storage) DeleteFileWithin(ctx context.Context, path, expectedPrefix string) error {
	bucket, key, err := s.resolve(path)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(key, expectedPrefix) {
		return fmt.Errorf("refusing to delete object %q outside %q", key, expectedPrefix)
	}

	return deleteObject(ctx, bucket, key)
}

func (s *B2Storage) ListFiles(prefix string) ([]FileInfo, error) {
	var results []FileInfo

	iter := s.PrivateBucket.List(context.Background(), b2.ListPrefix(prefix))
	for iter.Next() {
		obj := iter.Object()
		name := obj.Name()

		// Skip folders
		if strings.HasSuffix(name, "/") {
			continue
		}

		results = append(results, FileInfo{
			FileName:    name,
			DownloadURL: s.objectURL(s.PrivateBucket, name),
		})
	}

	if err := iter.Err(); err != nil {
		return nil, fmt.Errorf("failed to list files with prefix %q: %w", prefix, err)
	}

	return results, nil
}
