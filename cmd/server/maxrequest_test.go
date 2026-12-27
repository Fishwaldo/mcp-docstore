// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package server_test

import (
	"crypto/tls"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/Fishwaldo/mcp-docstore/internal/oauthsrv/idptest"
)

// TestMaxRequestBytesGovernsMCP proves max_request_bytes is the effective limit on /mcp in
// both directions: the SDK's own 4 MiB default must not undercut a higher configured value.
func TestMaxRequestBytesGovernsMCP(t *testing.T) {
	const bodySize = 5 << 20
	for _, tc := range []struct {
		name, extra string
		want        int
	}{
		{"default rejects", "", http.StatusRequestEntityTooLarge},
		{"raised accepts", "max_request_bytes: 8388608\n", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idp := idptest.New(t)
			idp.User.Email = "user@acme.com"
			addr := freeAddr(t)
			stop := runServer(t, writeConfig(t, baseConfig(t, idp, addr, "")+tc.extra))
			defer stop()
			waitReady(t, addr)

			redirectURI := "https://" + conformanceRedirectURIHost + "/cb"
			clientID, clientSecret, _ := registerClient(t, addr, redirectURI, "Max Request Client")
			query, verifier := authorizeQuery(clientID, redirectURI, "state-m-0123456789abcdef0123456789", "", "")
			browser := newBrowser(t, &tls.Config{RootCAs: idp.RootCAs}, conformanceRedirectURIHost, "docs.example.com", addr)
			code, _ := obtainAuthCode(t, browser, addr, query)
			status, tok := exchangeToken(t, addr, clientID, clientSecret, code, redirectURI, verifier, "")
			require.Equal(t, http.StatusOK, status, "token exchange failed: %v", tok)
			accessToken, _ := tok["access_token"].(string)

			body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"` +
				strings.Repeat("x", bodySize) + `","version":"0"}}}`
			req, err := http.NewRequest(http.MethodPost, "http://"+addr+"/mcp", strings.NewReader(body))
			require.NoError(t, err)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			req.Header.Set("Authorization", "Bearer "+accessToken)
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			_, _ = io.Copy(io.Discard, resp.Body)
			require.Equal(t, tc.want, resp.StatusCode)
		})
	}
}
