// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package store

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/Fishwaldo/mcp-docstore/internal/ent/user"
	"github.com/stretchr/testify/require"
)

// newTestStore returns a migrated in-memory store for tests.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open("sqlite", "file:"+t.Name()+"?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	require.NoError(t, err)
	require.NoError(t, s.Migrate(context.Background()))
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestOpenAndMigrate(t *testing.T) {
	s := newTestStore(t)
	require.NotNil(t, s.client)
}

func TestOpenSQLiteRequiresForeignKeysPragma(t *testing.T) {
	// No _pragma=foreign_keys(1): cascade deletes would silently orphan rows, so Open
	// must fail fast rather than run with FKs off.
	_, err := Open("sqlite", "file:nofk-"+t.Name()+"?mode=memory&cache=shared")
	require.Error(t, err)

	// With the pragma, Open succeeds.
	s, err := Open("sqlite", "file:fk-"+t.Name()+"?mode=memory&cache=shared&_pragma=foreign_keys(1)")
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
}

func TestSQLiteConcurrentWritesWaitForTheLock(t *testing.T) {
	s, err := Open("sqlite", "file:"+filepath.Join(t.TempDir(), "docstore.db")+"?_pragma=foreign_keys(1)")
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.Close() })
	require.NoError(t, s.Migrate(context.Background()))
	ctx, id := fixture(t, s)
	p, err := s.CreateProject(ctx, id, "Notes", "", "private")
	require.NoError(t, err)

	const writers, edits = 8, 10
	errs := make(chan error, writers*edits*3)
	var wg sync.WaitGroup
	for w := range writers {
		wg.Go(func() {
			d, err := s.CreateDocument(ctx, id, p.ID, NewDocument{Title: fmt.Sprintf("doc %d", w)})
			if err != nil {
				errs <- err
				return
			}
			for i := range edits {
				_, err := s.UpsertUser(ctx, id.TenantID, fmt.Sprintf("sub-%d", w), fmt.Sprintf("u%d-%d@acme.com", w, i), false)
				errs <- err
				body := fmt.Sprintf("edit %d", i)
				_, err = s.EditDocument(ctx, id, d.ID, EditDocument{BaseVersion: i + 1, Body: &body})
				errs <- err
				_, err = s.ShareProjectGroups(ctx, id, p.ID, []string{fmt.Sprintf("group-%d-%d", w, i)}, "read")
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
}

func TestSQLiteBusyTimeout(t *testing.T) {
	const fk = "?_pragma=foreign_keys(1)"
	for name, tc := range map[string]struct {
		params string
		want   int
	}{
		"default":              {fk, 5000},
		"set with a pragma":    {fk + "&_pragma=busy_timeout(1234)", 1234},
		"set with a shorthand": {fk + "&_busy_timeout=1234", 1234},
		"set with the alias":   {fk + "&_timeout=1234", 1234},
	} {
		t.Run(name, func(t *testing.T) {
			db, err := openDB("sqlite", "file:"+filepath.Join(t.TempDir(), "docstore.db")+tc.params)
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			var got int
			require.NoError(t, db.QueryRow("PRAGMA busy_timeout;").Scan(&got))
			require.Equal(t, tc.want, got)
		})
	}
}

func TestUpsertTenantAndUser(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	ten, err := s.EnsureTenant(ctx, "acme", "Acme Corp")
	require.NoError(t, err)
	require.Equal(t, "acme", ten.Key)

	// First upsert creates the user.
	u1, err := s.UpsertUser(ctx, ten.ID, "sub-123", "alice@acme.com", false)
	require.NoError(t, err)
	require.Equal(t, "alice@acme.com", u1.Email)

	// Second upsert with same subject returns the same user (email refreshed).
	u2, err := s.UpsertUser(ctx, ten.ID, "sub-123", "alice2@acme.com", false)
	require.NoError(t, err)
	require.Equal(t, u1.ID, u2.ID)
	require.Equal(t, "alice2@acme.com", u2.Email)

	// EnsureTenant is idempotent by key.
	ten2, err := s.EnsureTenant(ctx, "acme", "Acme Corp (renamed)")
	require.NoError(t, err)
	require.Equal(t, ten.ID, ten2.ID)
}

// Security-critical invariant: a subject already bound to one tenant cannot be
// re-bound to another (external_subject is globally unique → single-tenant binding).
func TestUpsertUserRejectsCrossTenantRebinding(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	tenA, err := s.EnsureTenant(ctx, "acme", "Acme")
	require.NoError(t, err)
	tenB, err := s.EnsureTenant(ctx, "globex", "Globex")
	require.NoError(t, err)

	_, err = s.UpsertUser(ctx, tenA.ID, "sub-shared", "x@acme.com", false)
	require.NoError(t, err)

	// Same subject, different tenant → rejected with ErrInvalid, nothing rebound.
	_, err = s.UpsertUser(ctx, tenB.ID, "sub-shared", "x@globex.com", false)
	require.ErrorIs(t, err, ErrInvalid)
}

func TestUpsertUserReconcilesAdminRole(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()
	ten, err := st.EnsureTenant(ctx, "acme", "Acme")
	require.NoError(t, err)

	u, err := st.UpsertUser(ctx, ten.ID, "sub-1", "alice@acme.com", true)
	require.NoError(t, err)
	require.Equal(t, user.RoleAdmin, u.Role)

	u, err = st.UpsertUser(ctx, ten.ID, "sub-1", "alice@acme.com", false)
	require.NoError(t, err)
	require.Equal(t, user.RoleMember, u.Role)
}

// The concurrent-first-login branch in UpsertUser (User.Create hits the unique
// external_subject constraint, then re-queries and reconciles the existing row) cannot be
// forced deterministically in a single-connection in-memory test: it requires two
// simultaneous Creates racing on the same subject. Its correctness rests on the unique
// index on external_subject plus the shared reconciliation path exercised by
// TestUpsertTenantAndUser and TestUpsertUserReconcilesAdminRole, and is verified by review.
func TestUpsertUserRejectsEmptySubject(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()
	ten, err := s.EnsureTenant(ctx, "acme", "Acme")
	require.NoError(t, err)

	_, err = s.UpsertUser(ctx, ten.ID, "", "alice@acme.com", false)
	require.ErrorIs(t, err, ErrInvalid)
}
