// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
)

// OAuthRetiredClient records a deleted client_id forever, so the ID can never be registered
// again and inherit whatever still refers to the old client.
type OAuthRetiredClient struct{ ent.Schema }

func (OAuthRetiredClient) Mixin() []ent.Mixin { return []ent.Mixin{BaseMixin{}} }

func (OAuthRetiredClient) Fields() []ent.Field {
	return []ent.Field{
		field.String("client_id").Unique().Immutable().NotEmpty(),
	}
}
