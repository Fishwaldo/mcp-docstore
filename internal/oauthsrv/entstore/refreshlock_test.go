// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package entstore

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

func TestProviderRefreshLock_HeldThenReleased(t *testing.T) {
	s, _ := newTestEntStore(t)
	ctx := context.Background()

	value, acquired, err := s.AcquireProviderRefreshLock(ctx, "user-1", time.Minute)
	require.NoError(t, err)
	require.True(t, acquired)
	require.NotEmpty(t, value)

	_, acquired, err = s.AcquireProviderRefreshLock(ctx, "user-1", time.Minute)
	require.NoError(t, err, "a held lock is not an error")
	require.False(t, acquired)

	_, acquired, err = s.AcquireProviderRefreshLock(ctx, "user-2", time.Minute)
	require.NoError(t, err)
	require.True(t, acquired, "locks are per user")

	require.NoError(t, s.ReleaseProviderRefreshLock(ctx, "user-1", value))
	next, acquired, err := s.AcquireProviderRefreshLock(ctx, "user-1", time.Minute)
	require.NoError(t, err)
	require.True(t, acquired)
	require.NotEqual(t, value, next, "lock values are single-use")
}

func TestProviderRefreshLock_ExpiredHolderIsReplacedAndCannotReleaseSuccessor(t *testing.T) {
	s, _ := newTestEntStore(t)
	ctx := context.Background()

	stale, acquired, err := s.AcquireProviderRefreshLock(ctx, "user", -time.Second)
	require.NoError(t, err)
	require.True(t, acquired)

	_, acquired, err = s.AcquireProviderRefreshLock(ctx, "user", time.Minute)
	require.NoError(t, err)
	require.True(t, acquired, "an expired lock must not wedge the user")

	require.NoError(t, s.ReleaseProviderRefreshLock(ctx, "user", stale))
	_, acquired, err = s.AcquireProviderRefreshLock(ctx, "user", time.Minute)
	require.NoError(t, err)
	require.False(t, acquired, "the stale holder must not release its successor's lock")
}

func TestProviderRefreshLock_NeverStoresRawKey(t *testing.T) {
	s, client := newTestEntStore(t)
	ctx := context.Background()

	_, _, err := s.AcquireProviderRefreshLock(ctx, "could-be-a-token", time.Minute)
	require.NoError(t, err)
	require.Equal(t, hashToken("could-be-a-token"), client.OAuthProviderRefreshLock.Query().OnlyX(ctx).LockKey)
}

func TestProviderRefreshLock_ConcurrentSingleWinner(t *testing.T) {
	s, _ := newTestEntStore(t)
	ctx := context.Background()

	var winners atomic.Int32
	ready := make(chan struct{})
	var g errgroup.Group
	for range 100 {
		g.Go(func() error {
			<-ready
			_, acquired, err := s.AcquireProviderRefreshLock(ctx, "user", time.Minute)
			if acquired {
				winners.Add(1)
			}
			return err
		})
	}
	close(ready)
	require.NoError(t, g.Wait())
	require.Equal(t, int32(1), winners.Load())
}
