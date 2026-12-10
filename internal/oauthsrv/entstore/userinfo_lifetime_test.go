// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package entstore

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Fishwaldo/mcp-docstore/internal/ent"
	"github.com/Fishwaldo/mcp-docstore/internal/ent/oauthuserinfo"
)

func userInfoExpiry(t *testing.T, client *ent.Client, userID string) time.Time {
	t.Helper()
	row, err := client.OAuthUserInfo.Query().Where(oauthuserinfo.UserID(userID)).Only(context.Background())
	require.NoError(t, err)
	return row.ExpiresAt
}

// A user's cached userinfo is what puts the email claim into every access token minted on a
// refresh. Saving a refresh token must therefore keep that userinfo alive at least as long as
// the refresh token, or the sweeper deletes it while the session is still refreshing and the
// next access token is minted without an email.
func TestSaveRefreshTokenWithFamilyExtendsUserInfo(t *testing.T) {
	s, client := newTestEntStore(t)
	ctx := context.Background()

	require.NoError(t, s.SaveUserInfo(ctx, "user-1", testUserInfo()))
	rtExpiry := time.Now().Add(7 * 24 * time.Hour)
	require.NoError(t, s.SaveRefreshTokenWithFamily(ctx, "rt-1", "user-1", "client-1", "family-1", 0, rtExpiry))

	require.WithinDuration(t, rtExpiry, userInfoExpiry(t, client, "user-1"), time.Second)

	_, err := s.DeleteExpired(ctx, time.Now().Add(48*time.Hour))
	require.NoError(t, err)
	got, err := s.GetUserInfo(ctx, "user-1")
	require.NoError(t, err)
	require.Equal(t, "user@example.com", got.Email)
}

func TestSaveRefreshTokenExtendsUserInfo(t *testing.T) {
	s, client := newTestEntStore(t)
	ctx := context.Background()

	require.NoError(t, s.SaveUserInfo(ctx, "user-1", testUserInfo()))
	rtExpiry := time.Now().Add(7 * 24 * time.Hour)
	require.NoError(t, s.SaveRefreshToken(ctx, "rt-1", "user-1", rtExpiry))

	require.WithinDuration(t, rtExpiry, userInfoExpiry(t, client, "user-1"), time.Second)
}

func TestSaveRefreshTokenNeverShortensUserInfo(t *testing.T) {
	s, client := newTestEntStore(t)
	ctx := context.Background()

	require.NoError(t, s.SaveUserInfo(ctx, "user-1", testUserInfo()))
	before := userInfoExpiry(t, client, "user-1")
	require.NoError(t, s.SaveRefreshTokenWithFamily(ctx, "rt-1", "user-1", "client-1", "family-1", 0, time.Now().Add(time.Minute)))

	require.Equal(t, before, userInfoExpiry(t, client, "user-1"))
}

func TestSaveRefreshTokenWithoutUserInfo(t *testing.T) {
	s, client := newTestEntStore(t)
	ctx := context.Background()

	require.NoError(t, s.SaveRefreshTokenWithFamily(ctx, "rt-1", "user-1", "client-1", "family-1", 0, time.Now().Add(time.Hour)))

	count, err := client.OAuthUserInfo.Query().Count(ctx)
	require.NoError(t, err)
	require.Zero(t, count)
}

// A fresh login re-saves userinfo with the provider-token TTL. When another of the user's
// sessions has already extended the row to its refresh token's lifetime, the re-save must not
// cut that back, or the other session loses its email claim once the shorter expiry passes.
func TestSaveUserInfoNeverShortensExpiry(t *testing.T) {
	s, client := newTestEntStore(t)
	ctx := context.Background()

	require.NoError(t, s.SaveUserInfo(ctx, "user-1", testUserInfo()))
	rtExpiry := time.Now().Add(7 * 24 * time.Hour)
	require.NoError(t, s.SaveRefreshTokenWithFamily(ctx, "rt-1", "user-1", "client-1", "family-1", 0, rtExpiry))

	updated := testUserInfo()
	updated.Name = "Renamed User"
	require.NoError(t, s.SaveUserInfo(ctx, "user-1", updated))

	require.WithinDuration(t, rtExpiry, userInfoExpiry(t, client, "user-1"), time.Second)
	got, err := s.GetUserInfo(ctx, "user-1")
	require.NoError(t, err)
	require.Equal(t, "Renamed User", got.Name)
}
