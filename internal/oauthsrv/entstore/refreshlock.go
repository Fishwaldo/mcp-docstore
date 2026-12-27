// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package entstore

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/Fishwaldo/mcp-docstore/internal/ent"
	"github.com/Fishwaldo/mcp-docstore/internal/ent/oauthproviderrefreshlock"
)

// AcquireProviderRefreshLock takes the refresh lock for userID, returning acquired=false when
// another holder has it. The unique lock_key decides between concurrent callers, so the lock
// holds across every replica sharing the database.
func (s *Store) AcquireProviderRefreshLock(ctx context.Context, userID string, ttl time.Duration) (string, bool, error) {
	if userID == "" {
		return "", false, errors.New("userID cannot be empty")
	}

	key := hashToken(userID)
	now := time.Now()
	if _, err := s.client.OAuthProviderRefreshLock.Delete().
		Where(oauthproviderrefreshlock.LockKey(key), oauthproviderrefreshlock.ExpiresAtLTE(now)).
		Exec(ctx); err != nil {
		return "", false, err
	}

	value := rand.Text()
	err := s.client.OAuthProviderRefreshLock.Create().
		SetLockKey(key).
		SetLockValue(value).
		SetExpiresAt(now.Add(ttl)).
		Exec(ctx)
	if ent.IsConstraintError(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return value, true, nil
}

// ReleaseProviderRefreshLock releases the lock only while lockValue still holds it, so a slow
// holder whose lock expired cannot release its successor's.
func (s *Store) ReleaseProviderRefreshLock(ctx context.Context, userID, lockValue string) error {
	_, err := s.client.OAuthProviderRefreshLock.Delete().
		Where(oauthproviderrefreshlock.LockKey(hashToken(userID)), oauthproviderrefreshlock.LockValue(lockValue)).
		Exec(ctx)
	return err
}
