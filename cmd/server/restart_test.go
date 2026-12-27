// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package server_test

import (
	"context"
	"crypto/tls"
	"net/http"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Fishwaldo/mcp-docstore/internal/oauthsrv/idptest"
)

type bearerTransport string

func (b bearerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

// TestMCPClientSurvivesRestart: a client on the sessionless protocol keeps working across a
// server restart without reconnecting, and an older client is still served.
func TestMCPClientSurvivesRestart(t *testing.T) {
	idp := idptest.New(t)
	idp.User.Email = "user@acme.com"
	addr := freeAddr(t)
	cfgPath := writeConfig(t, baseConfig(t, idp, addr, ""))
	stop := runServer(t, cfgPath)
	waitReady(t, addr)

	redirectURI := "https://" + conformanceRedirectURIHost + "/cb"
	clientID, secret, _ := registerClient(t, addr, redirectURI, "Restart Client")
	query, verifier := authorizeQuery(clientID, redirectURI, "state-r-0123456789abcdef0123456789", "openid profile email groups offline_access", "")
	browser := newBrowser(t, &tls.Config{RootCAs: idp.RootCAs}, conformanceRedirectURIHost, "docs.example.com", addr)
	code, _ := obtainAuthCode(t, browser, query)
	status, tok := exchangeToken(t, addr, clientID, secret, code, redirectURI, verifier, "")
	require.Equal(t, http.StatusOK, status)
	accessToken, ok := tok["access_token"].(string)
	require.True(t, ok)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	connect := func(version string) *sdk.ClientSession {
		client := sdk.NewClient(&sdk.Implementation{Name: "restart-test", Version: "1"}, nil)
		cs, err := client.Connect(ctx, &sdk.StreamableClientTransport{
			Endpoint:             "http://" + addr + "/mcp",
			HTTPClient:           &http.Client{Transport: bearerTransport(accessToken)},
			DisableStandaloneSSE: true,
		}, &sdk.ClientSessionOptions{ProtocolVersion: version})
		require.NoError(t, err)
		require.Equal(t, version, cs.InitializeResult().ProtocolVersion)
		return cs
	}
	listProjects := func(cs *sdk.ClientSession) error {
		res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "list_projects"})
		if err == nil {
			require.False(t, res.IsError)
		}
		return err
	}

	current := connect("2026-07-28")
	require.NoError(t, listProjects(current))
	old := connect("2025-11-25")
	require.NoError(t, listProjects(old))
	require.NoError(t, old.Close())

	stop()
	stop = runServer(t, cfgPath)
	defer stop()
	waitReady(t, addr)

	require.NoError(t, listProjects(current), "a sessionless client must not notice the restart")
	require.NoError(t, current.Close())
	old = connect("2025-11-25")
	require.NoError(t, listProjects(old))
	require.NoError(t, old.Close())
}
