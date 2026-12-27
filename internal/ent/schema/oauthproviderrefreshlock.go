// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// OAuthProviderRefreshLock is the per-user lock that keeps two replicas from spending the same
// single-use upstream refresh token at once. lock_key is a hash because the library may key the
// lock by a token value. An expired row counts as free, so a crashed holder cannot wedge a user.
type OAuthProviderRefreshLock struct{ ent.Schema }

func (OAuthProviderRefreshLock) Mixin() []ent.Mixin { return []ent.Mixin{BaseMixin{}} }

func (OAuthProviderRefreshLock) Fields() []ent.Field {
	return []ent.Field{
		field.String("lock_key").Unique().Immutable().NotEmpty(),
		field.String("lock_value").Immutable().Sensitive().NotEmpty(),
		field.Time("expires_at").Immutable(),
	}
}

func (OAuthProviderRefreshLock) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("expires_at"), // the sweep scans by expiry
	}
}
