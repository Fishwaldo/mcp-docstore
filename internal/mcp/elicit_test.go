// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/Fishwaldo/mcp-docstore/internal/store"
)

// TestConfirmationOverHTTP drives every destructive tool through the Streamable HTTP
// transport on both sides of the 2026-07-28 protocol, which replaced server-initiated
// elicitation with input requests that the client answers by retrying the call. The SDK
// serves that protocol only from a stateless handler; a stateful one, as cmd/server runs,
// negotiates such clients down.
func TestConfirmationOverHTTP(t *testing.T) {
	for _, tc := range []struct {
		name, requested, negotiated string
		stateless                   bool
	}{
		{"legacy", "2025-06-18", "2025-06-18", false},
		{"negotiated-down", "2026-07-28", "2025-11-25", false},
		{"stateless", "2026-07-28", "2026-07-28", true},
	} {
		for _, action := range []string{"accept", "decline", "cancel"} {
			for _, tool := range []string{"delete_document", "delete_project", "restore_snapshot"} {
				t.Run(tc.name+"/"+action+"/"+tool, func(t *testing.T) {
					svc, _, id, pid := newSvc(t)
					ctx := context.Background()
					d, err := svc.CreateDocument(ctx, id, pid, store.NewDocument{Title: "T", Body: "v1"})
					require.NoError(t, err)
					body := "v2"
					edited, err := svc.EditReplace(ctx, id, d.ID, d.Version, nil, &body, nil, "edit")
					require.NoError(t, err)

					srv := NewMCPServer(svc, func(*sdk.CallToolRequest) (store.Identity, bool) { return id, true }, nil, nil, "test", "")
					httpSrv := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv },
						&sdk.StreamableHTTPOptions{Stateless: tc.stateless}))
					t.Cleanup(httpSrv.Close)

					var prompts []string
					client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, &sdk.ClientOptions{
						ElicitationHandler: func(_ context.Context, req *sdk.ElicitRequest) (*sdk.ElicitResult, error) {
							prompts = append(prompts, req.Params.Message)
							return &sdk.ElicitResult{Action: action}, nil
						},
					})
					cs, err := client.Connect(ctx, &sdk.StreamableClientTransport{Endpoint: httpSrv.URL},
						&sdk.ClientSessionOptions{ProtocolVersion: tc.requested})
					require.NoError(t, err)
					t.Cleanup(func() { cs.Close() })
					require.Equal(t, tc.negotiated, cs.InitializeResult().ProtocolVersion)

					args := map[string]map[string]any{
						"delete_document":  {"document_id": d.ID.String()},
						"delete_project":   {"project_id": pid.String()},
						"restore_snapshot": {"document_id": d.ID.String(), "version": d.Version, "base_version": edited.Version},
					}[tool]
					res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: tool, Arguments: args})
					require.NoError(t, err)
					require.Len(t, prompts, 1, "the user must be asked exactly once")
					require.Equal(t, action != "accept", res.IsError)

					got, err := svc.GetDocument(ctx, id, d.ID)
					switch {
					case action != "accept":
						require.NoError(t, err)
						require.Equal(t, "v2", got.Body)
					case tool == "restore_snapshot":
						require.NoError(t, err)
						require.Equal(t, "v1", got.Body)
					default:
						require.ErrorIs(t, err, store.ErrNotFound)
					}
				})
			}
		}
	}
}
