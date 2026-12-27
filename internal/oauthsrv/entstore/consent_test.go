// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package entstore

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/giantswarm/mcp-oauth/security"
	"github.com/giantswarm/mcp-oauth/storage"
	"github.com/stretchr/testify/require"
	"golang.org/x/sync/errgroup"
)

func TestPendingConsent_AnsweredOnce(t *testing.T) {
	s, _ := newTestEntStore(t)
	ctx := context.Background()

	require.NoError(t, s.SavePendingConsent(ctx, "browser", "consent", []byte("sealed"), time.Now().Add(time.Minute)))

	_, err := s.ConsumePendingConsent(ctx, "other-browser", "consent")
	require.ErrorIs(t, err, storage.ErrPendingConsentNotFound, "another browser must not answer it")

	got, err := s.ConsumePendingConsent(ctx, "browser", "consent")
	require.NoError(t, err)
	require.Equal(t, []byte("sealed"), got)

	_, err = s.ConsumePendingConsent(ctx, "browser", "consent")
	require.ErrorIs(t, err, storage.ErrPendingConsentNotFound)
}

func TestPendingConsent_Expired(t *testing.T) {
	s, client := newTestEntStore(t)
	ctx := context.Background()

	require.Error(t, s.SavePendingConsent(ctx, "browser", "consent", []byte("x"), time.Now().Add(-time.Second)))

	require.NoError(t, client.OAuthPendingConsent.Create().SetBrowserID("browser").SetConsentID("consent").
		SetData([]byte("x")).SetSize(1).SetExpiresAt(time.Now().Add(-time.Second)).Exec(ctx))
	_, err := s.ConsumePendingConsent(ctx, "browser", "consent")
	require.ErrorIs(t, err, storage.ErrPendingConsentNotFound)
}

func TestPendingConsent_Limits(t *testing.T) {
	ctx := context.Background()
	expiry := time.Now().Add(time.Minute)

	t.Run("per browser", func(t *testing.T) {
		s, _ := newTestEntStore(t)
		for i := range storage.MaxPendingConsentsPerBrowser {
			require.NoError(t, s.SavePendingConsent(ctx, "browser", fmt.Sprint(i), []byte("x"), expiry))
		}
		require.ErrorIs(t, s.SavePendingConsent(ctx, "browser", "one-more", []byte("x"), expiry), storage.ErrPendingConsentLimit)
		require.NoError(t, s.SavePendingConsent(ctx, "other", "0", []byte("x"), expiry), "other browsers are unaffected")
	})

	t.Run("total size", func(t *testing.T) {
		s, _ := newTestEntStore(t)
		big := make([]byte, storage.MaxPendingConsentSize)
		for i := range maxPendingConsentTotalBytes / len(big) {
			require.NoError(t, s.SavePendingConsent(ctx, fmt.Sprint("browser-", i), "c", big, expiry))
		}
		require.ErrorIs(t, s.SavePendingConsent(ctx, "late", "c", []byte("x"), expiry), storage.ErrPendingConsentLimit)
	})
}

func TestPendingConsent_ConcurrentSingleWinner(t *testing.T) {
	s, _ := newTestEntStore(t)
	ctx := context.Background()
	require.NoError(t, s.SavePendingConsent(ctx, "browser", "consent", []byte("x"), time.Now().Add(time.Minute)))

	requireSingleWinner(t, storage.ErrPendingConsentNotFound, func() error {
		_, err := s.ConsumePendingConsent(ctx, "browser", "consent")
		return err
	})
}

func TestConsumeAuthorizationState(t *testing.T) {
	s, _ := newTestEntStore(t)
	ctx := context.Background()

	_, err := s.ConsumeAuthorizationState(ctx, "unknown")
	require.ErrorIs(t, err, storage.ErrAuthorizationStateNotFound)

	expired := testAuthState("state-expired", "provider-expired")
	expired.ExpiresAt = time.Now().Add(-time.Hour)
	require.NoError(t, s.SaveAuthorizationState(ctx, expired))
	_, err = s.ConsumeAuthorizationState(ctx, "provider-expired")
	require.ErrorIs(t, err, storage.ErrTokenExpired)

	require.NoError(t, s.SaveAuthorizationState(ctx, testAuthState("state", "provider")))
	requireSingleWinner(t, storage.ErrAuthorizationStateNotFound, func() error {
		_, err := s.ConsumeAuthorizationState(ctx, "provider")
		return err
	})
}

func requireSingleWinner(t *testing.T, loserErr error, attempt func() error) {
	t.Helper()
	var winners atomic.Int32
	ready := make(chan struct{})
	var g errgroup.Group
	for range 100 {
		g.Go(func() error {
			<-ready
			err := attempt()
			if err == nil {
				winners.Add(1)
			}
			if errors.Is(err, loserErr) {
				return nil
			}
			return err
		})
	}
	close(ready)
	require.NoError(t, g.Wait())
	require.Equal(t, int32(1), winners.Load())
}

func TestConsentCookieKey(t *testing.T) {
	s, client := newTestEntStore(t)
	ctx := context.Background()

	key, err := s.ConsentCookieKey(ctx, "https://a.example")
	require.NoError(t, err)
	require.Len(t, key, 32)

	enc, err := security.NewEncryptor([]byte("0123456789abcdef0123456789abcdef"))
	require.NoError(t, err)
	replica, err := New(client, enc, time.Hour).ConsentCookieKey(ctx, "https://a.example")
	require.NoError(t, err)
	require.Equal(t, key, replica, "replicas must agree")

	other, err := s.ConsentCookieKey(ctx, "https://b.example")
	require.NoError(t, err)
	require.NotEqual(t, key, other)

	off, err := security.NewEncryptor(nil)
	require.NoError(t, err)
	_, err = New(client, off, time.Hour).ConsentCookieKey(ctx, "https://a.example")
	require.Error(t, err)
}
