// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package mcp

import (
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Fishwaldo/mcp-docstore/internal/store"
)

// confirmationKey identifies the confirmation prompt among a call's input requests.
const confirmationKey = "confirmation"

// confirm gates a destructive action. If the client supports elicitation, the first call
// returns a non-nil result carrying the prompt (message describes the impact), which the
// handler must return as is; the SDK then re-invokes the handler with the user's answer,
// approving only on action "accept". Otherwise it requires the caller to have passed
// confirm=true. The action is approved only when both return values are nil; decline/cancel,
// or a missing confirm, returns an error explaining how to proceed.
func confirm(req *sdk.CallToolRequest, message string, confirmArg bool) (*sdk.CallToolResult, error) {
	if clientSupportsElicitation(req) {
		answer, answered := req.Params.InputResponses[confirmationKey]
		if !answered {
			return &sdk.CallToolResult{
				InputRequests: sdk.InputRequestMap{
					confirmationKey: &sdk.ElicitParams{
						Mode:    "form",
						Message: message,
						RequestedSchema: map[string]any{
							"type":       "object",
							"properties": map[string]any{},
						},
					},
				},
			}, nil
		}
		if res, ok := answer.(*sdk.ElicitResult); !ok || res == nil || res.Action != "accept" {
			return nil, fmt.Errorf("action cancelled by user")
		}
		return nil, nil
	}
	if !confirmArg {
		return nil, fmt.Errorf("%w: this action is destructive; retry with confirm=true to proceed", store.ErrInvalid)
	}
	return nil, nil
}

func clientSupportsElicitation(req *sdk.CallToolRequest) bool {
	ip := req.Session.InitializeParams()
	return ip != nil && ip.Capabilities != nil && ip.Capabilities.Elicitation != nil
}
