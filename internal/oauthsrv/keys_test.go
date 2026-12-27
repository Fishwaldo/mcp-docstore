// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package oauthsrv

import (
	"context"
	"database/sql"
	"encoding/hex"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite" // registers "sqlite" driver

	"github.com/Fishwaldo/mcp-docstore/internal/ent"
)

// newTestEntClient mirrors internal/oauthsrv/entstore's newTestEntStore DSN pattern: a named
// shared in-memory SQLite database, since a private ":memory:" DSN would give each pooled
// connection its own empty database.
func newTestEntClient(t *testing.T) *ent.Client {
	t.Helper()

	db, err := sql.Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	require.NoError(t, err)
	drv := entsql.OpenDB(dialect.SQLite, db)
	client := ent.NewClient(ent.Driver(drv))
	t.Cleanup(func() { _ = client.Close() })

	require.NoError(t, client.Schema.Create(context.Background()))
	return client
}

func TestLoadOrCreateKeyMaterial_FirstCallCreates(t *testing.T) {
	client := newTestEntClient(t)
	ctx := context.Background()

	km, err := LoadOrCreateKeyMaterial(ctx, client)
	require.NoError(t, err)
	require.NotNil(t, km)

	require.NotNil(t, km.Signer)
	require.Equal(t, "P-256", km.Signer.Curve.Params().Name)
	require.NotEmpty(t, km.KID)
	require.Len(t, km.EncryptionKey, 32)
}

func TestLoadOrCreateKeyMaterial_SecondCallPersists(t *testing.T) {
	client := newTestEntClient(t)
	ctx := context.Background()

	first, err := LoadOrCreateKeyMaterial(ctx, client)
	require.NoError(t, err)

	second, err := LoadOrCreateKeyMaterial(ctx, client)
	require.NoError(t, err)

	require.Equal(t, first.Signer.D, second.Signer.D)
	require.Equal(t, first.KID, second.KID)
	require.Equal(t, first.EncryptionKey, second.EncryptionKey)
}

func TestLoadOrCreateKeyMaterial_FreshCallsOnSameDBAgree(t *testing.T) {
	client := newTestEntClient(t)
	ctx := context.Background()

	first, err := LoadOrCreateKeyMaterial(ctx, client)
	require.NoError(t, err)

	second, err := LoadOrCreateKeyMaterial(ctx, client)
	require.NoError(t, err)

	require.Equal(t, first.KID, second.KID)
	require.Equal(t, first.EncryptionKey, second.EncryptionKey)
}

// The at-rest key must never change for an existing master secret: every encrypted row in every
// deployment depends on it. The expected value was captured before other derivations were removed.
const (
	knownAnswerMasterHex        = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"
	knownAnswerEncryptionKeyHex = "6c2abd2a4fde16ee443e3f96d48dd853c209c5522730ebf5f016f0bfca4f8ef4"
)

func TestDeriveKey_KnownAnswer(t *testing.T) {
	master, err := hex.DecodeString(knownAnswerMasterHex)
	require.NoError(t, err)
	require.Len(t, master, masterKeyBytes)

	enc, err := deriveKey(master, hkdfInfoEncryptionKey)
	require.NoError(t, err)
	require.Equal(t, knownAnswerEncryptionKeyHex, hex.EncodeToString(enc))
}
