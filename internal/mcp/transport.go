// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package mcp

import (
	"net/http"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	protocolVersionHeader = "Mcp-Protocol-Version"
	// firstStatelessVersion is the protocol revision that dropped sessions. Revisions are
	// ISO dates, so they order as strings.
	firstStatelessVersion = "2026-07-28"
)

// NewHTTPHandler serves srv over Streamable HTTP. Requests at a sessionless protocol version
// are served statelessly, so they survive a restart and may reach any replica. Older clients
// state their capabilities only once, when they connect, so they keep a session: without it a
// destructive tool could not tell that the client is able to ask its user to confirm.
func NewHTTPHandler(srv *sdk.Server, opts sdk.StreamableHTTPOptions) http.Handler {
	getServer := func(*http.Request) *sdk.Server { return srv }
	opts.Stateless = false
	sessions := sdk.NewStreamableHTTPHandler(getServer, &opts)
	statelessOpts := opts
	statelessOpts.Stateless = true
	stateless := sdk.NewStreamableHTTPHandler(getServer, &statelessOpts)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(protocolVersionHeader) >= firstStatelessVersion {
			stateless.ServeHTTP(w, r)
			return
		}
		sessions.ServeHTTP(w, r)
	})
}
