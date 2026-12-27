// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package entstore

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/giantswarm/mcp-oauth/storage"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// fillFields sets every field of the struct v points at to a distinct non-zero value, failing on
// a type it does not know so a new library field cannot slip through unset.
func fillFields(t *testing.T, v any) {
	t.Helper()
	expiry := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	rv := reflect.ValueOf(v).Elem()
	for i := range rv.NumField() {
		name, f := rv.Type().Field(i).Name, rv.Field(i)
		switch f.Interface().(type) {
		case string:
			f.SetString("value-of-" + name)
		case bool:
			f.SetBool(true)
		case []string:
			f.Set(reflect.ValueOf([]string{name + "-1", name + "-2"}))
		case time.Time:
			f.Set(reflect.ValueOf(expiry))
		case json.RawMessage:
			f.Set(reflect.ValueOf(json.RawMessage(`{"field":"` + name + `"}`)))
		case map[string]any:
			f.Set(reflect.ValueOf(map[string]any{"field": name}))
		case *oauth2.Token:
			f.Set(reflect.ValueOf(&oauth2.Token{AccessToken: "at", TokenType: "Bearer", RefreshToken: "rt", Expiry: expiry}))
		default:
			t.Fatalf("field %s has type %s, which this test cannot fill", name, f.Type())
		}
	}
}

func requireSameFields(t *testing.T, want, got any, except ...string) {
	t.Helper()
	w, g := reflect.ValueOf(want).Elem(), reflect.ValueOf(got).Elem()
	skip := make(map[string]bool, len(except))
	for _, name := range except {
		skip[name] = true
	}
	for i := range w.NumField() {
		name := w.Type().Field(i).Name
		if skip[name] {
			continue
		}
		if at, ok := w.Field(i).Interface().(time.Time); ok {
			require.WithinDuration(t, at, g.Field(i).Interface().(time.Time), time.Second, name)
			continue
		}
		require.EqualValues(t, w.Field(i).Interface(), g.Field(i).Interface(), "field %s must survive storage", name)
	}
}

// TestEveryStorageFieldSurvives guards against a mcp-oauth upgrade adding a field that this
// package drops: that compiles, and several such fields are security checks.
func TestEveryStorageFieldSurvives(t *testing.T) {
	ctx := context.Background()

	t.Run("Client", func(t *testing.T) {
		s, _ := newTestEntStore(t)
		created := &storage.Client{}
		fillFields(t, created)
		require.NoError(t, s.SaveClient(ctx, created))
		got, err := s.GetClient(ctx, created.ClientID)
		require.NoError(t, err)
		requireSameFields(t, created, got, "UpdatedAt")

		// The update and compare-and-swap paths write their own column lists.
		blank := &storage.Client{
			ClientID: created.ClientID, ClientType: "public", TokenEndpointAuthMethod: "none", ClientName: "blank",
			RedirectURIs: []string{}, GrantTypes: []string{}, ResponseTypes: []string{}, Scopes: []string{},
		}
		require.NoError(t, s.SaveClient(ctx, blank))
		require.NoError(t, s.SaveClient(ctx, created))
		got, err = s.GetClient(ctx, created.ClientID)
		require.NoError(t, err)
		requireSameFields(t, created, got, "UpdatedAt")

		require.NoError(t, s.SaveClient(ctx, blank))
		require.NoError(t, s.UpdateClientRegistration(ctx, created, "", ""))
		got, err = s.GetClient(ctx, created.ClientID)
		require.NoError(t, err)
		requireSameFields(t, created, got, "UpdatedAt")
	})

	t.Run("AuthorizationState", func(t *testing.T) {
		s, _ := newTestEntStore(t)
		want := &storage.AuthorizationState{}
		fillFields(t, want)
		require.NoError(t, s.SaveAuthorizationState(ctx, want))
		got, err := s.ConsumeAuthorizationState(ctx, want.ProviderState)
		require.NoError(t, err)
		requireSameFields(t, want, got)
	})

	t.Run("AuthorizationCode", func(t *testing.T) {
		s, _ := newTestEntStore(t)
		want := &storage.AuthorizationCode{}
		fillFields(t, want)
		require.NoError(t, s.SaveAuthorizationCode(ctx, want))
		got, err := s.GetAuthorizationCode(ctx, want.Code)
		require.NoError(t, err)
		requireSameFields(t, want, got)
	})

	t.Run("TokenMetadata", func(t *testing.T) {
		s, _ := newTestEntStore(t)
		want := &storage.TokenMetadata{}
		fillFields(t, want)
		require.NoError(t, s.SaveTokenMetadata(ctx, "token", *want))
		got, err := s.GetTokenMetadata("token")
		require.NoError(t, err)
		// RetainUntil is the earliest time a revoked family may be forgotten. We keep revoked
		// families for revokedFamilyRetention, far past any access token's life.
		requireSameFields(t, want, got, "RetainUntil")
	})
}
