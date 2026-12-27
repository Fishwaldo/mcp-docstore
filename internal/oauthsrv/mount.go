// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package oauthsrv

import (
	"net/http"

	"github.com/giantswarm/mcp-oauth/handler"
)

// Mount registers every route the embedded authorization server serves onto mux: the OAuth flow
// endpoints and discovery documents from github.com/giantswarm/mcp-oauth. The library shows a
// human consent page on /oauth/authorize for every client except our first-party web SPA (see
// trustedWebClient), so a dynamically registered client cannot silently ride our single upstream
// registration to collect a user's identity.
func (s *Service) Mount(mux *http.ServeMux) {
	inner := http.NewServeMux()
	s.h.RegisterOAuthRoutes(inner, handler.OAuthRoutesOptions{MCPPath: "/mcp", IncludeMetadata: true})

	mux.Handle("/oauth/", inner)
	mux.Handle("/.well-known/", inner)
}
