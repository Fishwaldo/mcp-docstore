// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// maxPendingConsentBytes matches storage.MaxPendingConsentSize in mcp-oauth. It also makes MySQL
// pick a column type large enough for the payload.
const maxPendingConsentBytes = 1024 * 1024

// OAuthPendingConsent is an authorization request waiting for a human to answer the consent
// page. data is encrypted by the library before it gets here, and browser_id is a hash of the
// cookie that ties the request to one browser. A row is deleted when it is answered.
type OAuthPendingConsent struct{ ent.Schema }

func (OAuthPendingConsent) Mixin() []ent.Mixin { return []ent.Mixin{BaseMixin{}} }

func (OAuthPendingConsent) Fields() []ent.Field {
	return []ent.Field{
		field.String("browser_id").Immutable().NotEmpty(),
		field.String("consent_id").Immutable().NotEmpty(),
		field.Bytes("data").Immutable().Sensitive().MaxLen(maxPendingConsentBytes),
		field.Int("size").Immutable().NonNegative(),
		field.Time("expires_at").Immutable(),
	}
}

func (OAuthPendingConsent) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("browser_id", "consent_id").Unique(),
		index.Fields("expires_at"), // the sweep scans by expiry
	}
}
