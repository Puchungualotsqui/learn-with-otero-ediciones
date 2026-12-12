package storage

import (
	"context"
	"fmt"
	"net/url"
	"time"
)

func (s *B2Storage) GetTemporaryLink(ctx context.Context, key string, duration time.Duration) (string, error) {
	if s.PrivateBucket == nil {
		return "", fmt.Errorf("bucket not initialized")
	}

	if _, resolvedKey, err := s.resolve(key); err == nil {
		key = resolvedKey
	}

	token, err := s.PrivateBucket.AuthToken(ctx, key, duration)
	if err != nil {
		return "", fmt.Errorf("failed to get auth token: %w", err)
	}

	return fmt.Sprintf("https://%s/file/%s/%s?Authorization=%s",
		s.BaseUrl,
		s.PrivateBucket.Name(),
		escapeObjectKey(key),
		url.QueryEscape(token),
	), nil
}
