// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package server_test

import (
	"context"
	"crypto/tls"
	"database/sql"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/stretchr/testify/require"

	"github.com/Fishwaldo/mcp-docstore/internal/ent"
	"github.com/Fishwaldo/mcp-docstore/internal/oauthsrv/entstore"
	"github.com/Fishwaldo/mcp-docstore/internal/oauthsrv/idptest"
)

// openServerDB opens a second ent client on the running server's sqlite file, so a test can
// age the authorization server's rows as if wall-clock time had passed.
func openServerDB(t *testing.T, dbPath string) *ent.Client {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	require.NoError(t, err)
	client := ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// ageOAuthRows moves every expiry on the refresh path d into the past, which is what the
// authorization server sees once d has elapsed since those rows were written.
func ageOAuthRows(t *testing.T, client *ent.Client, d time.Duration) {
	t.Helper()
	ctx := context.Background()
	for _, r := range client.OAuthProviderToken.Query().AllX(ctx) {
		r.Update().SetExpiresAt(r.ExpiresAt.Add(-d)).ExecX(ctx)
	}
	for _, r := range client.OAuthUserInfo.Query().AllX(ctx) {
		r.Update().SetExpiresAt(r.ExpiresAt.Add(-d)).ExecX(ctx)
	}
	for _, r := range client.OAuthRefreshToken.Query().AllX(ctx) {
		r.Update().SetExpiresAt(r.ExpiresAt.Add(-d)).ExecX(ctx)
	}
	for _, r := range client.OAuthTokenMetadata.Query().AllX(ctx) {
		r.Update().SetExpiresAt(r.ExpiresAt.Add(-d)).ExecX(ctx)
	}
}

// TestRefreshKeepsEmailPastUserInfoTTL covers a session that keeps refreshing for longer than
// the cached userinfo's own TTL (24h) after login. Every access token minted on a refresh takes
// its email from that cache; if the sweeper removes it while the refresh tokens are still
// alive, the refreshed token carries no email, resolves to no tenant, and every /mcp call is
// refused until the user logs in again.
func TestRefreshKeepsEmailPastUserInfoTTL(t *testing.T) {
	idp := idptest.New(t)
	idp.User.Email = "user@acme.com"
	addr := freeAddr(t)
	dbPath := filepath.Join(t.TempDir(), "db.sqlite")
	stop := runServer(t, writeConfig(t, baseConfig(t, idp, addr, dbPath)))
	defer stop()
	waitReady(t, addr)

	redirectURI := "https://" + conformanceRedirectURIHost + "/cb-userinfo"
	clientID, clientSecret, _ := registerClient(t, addr, redirectURI, "Userinfo TTL Client")
	query, verifier := authorizeQuery(clientID, redirectURI, "state-ui-0123456789abcdef0123456789",
		"openid profile email groups offline_access", "")
	browser := newBrowser(t, &tls.Config{RootCAs: idp.RootCAs}, conformanceRedirectURIHost, "docs.example.com", addr)
	code, _ := obtainAuthCode(t, browser, addr, query)

	status, tok := exchangeToken(t, addr, clientID, clientSecret, code, redirectURI, verifier, "")
	require.Equal(t, http.StatusOK, status, "%v", tok)
	refreshTok, _ := tok["refresh_token"].(string)
	require.NotEmpty(t, refreshTok)

	db := openServerDB(t, dbPath)
	sweeper := entstore.New(db, nil, 0)

	// 20h after login the client refreshes, as an active session does every few minutes.
	ageOAuthRows(t, db, 20*time.Hour)
	status, tok = refreshToken(t, addr, clientID, clientSecret, refreshTok)
	require.Equal(t, http.StatusOK, status, "%v", tok)
	refreshTok, _ = tok["refresh_token"].(string)
	require.NotEmpty(t, refreshTok)

	// 25h after login: the login-time userinfo TTL has passed and the sweeper has run.
	ageOAuthRows(t, db, 5*time.Hour)
	_, err := sweeper.DeleteExpired(context.Background(), time.Now())
	require.NoError(t, err)

	status, tok = refreshToken(t, addr, clientID, clientSecret, refreshTok)
	require.Equal(t, http.StatusOK, status, "%v", tok)
	accessToken, _ := tok["access_token"].(string)
	require.NotEmpty(t, accessToken)

	require.Equal(t, idp.User.Email, decodeJWTPayload(t, accessToken)["email"],
		"an access token minted on refresh must still carry the user's email")
	require.NotEqual(t, http.StatusUnauthorized, mcpInitialize(t, addr, accessToken),
		"the refreshed access token must still resolve to the user's tenant")
}
