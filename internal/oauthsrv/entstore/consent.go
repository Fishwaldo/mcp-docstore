// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package entstore

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/giantswarm/mcp-oauth/storage"

	"github.com/Fishwaldo/mcp-docstore/internal/ent"
	"github.com/Fishwaldo/mcp-docstore/internal/ent/oauthpendingconsent"
)

// maxPendingConsents and maxPendingConsentTotalBytes bound what unauthenticated visitors can
// make the server store, using the same limits as the mcp-oauth in-memory backend.
const (
	maxPendingConsents          = 4096
	maxPendingConsentTotalBytes = 16 * 1024 * 1024
)

// ConsentCookieKey derives the consent cookie key for issuer from the at-rest encryption key,
// so every replica sharing the database uses the same one.
func (s *Store) ConsentCookieKey(_ context.Context, issuer string) ([]byte, error) {
	key, err := s.enc.ConsentCookieKey(issuer)
	if err != nil {
		return nil, err
	}
	if len(key) == 0 {
		return nil, errors.New("consent cookies require at-rest encryption")
	}
	return key, nil
}

// SavePendingConsent holds an authorization request until the consent page is answered,
// returning storage.ErrPendingConsentLimit when the browser or the server holds too many.
func (s *Store) SavePendingConsent(ctx context.Context, browserID, consentID string, data []byte, expiresAt time.Time) error {
	now := time.Now()
	if browserID == "" || consentID == "" || len(data) > storage.MaxPendingConsentSize || !expiresAt.After(now) {
		return errors.New("invalid pending consent")
	}

	inBrowser, err := s.client.OAuthPendingConsent.Query().
		Where(oauthpendingconsent.BrowserID(browserID), oauthpendingconsent.ExpiresAtGT(now)).
		Count(ctx)
	if err != nil {
		return err
	}
	var totals []struct {
		Count int           `json:"count"`
		Size  sql.NullInt64 `json:"size"`
	}
	if err := s.client.OAuthPendingConsent.Query().
		Where(oauthpendingconsent.ExpiresAtGT(now)).
		Aggregate(ent.Count(), ent.As(ent.Sum(oauthpendingconsent.FieldSize), "size")).
		Scan(ctx, &totals); err != nil {
		return err
	}
	if inBrowser >= storage.MaxPendingConsentsPerBrowser ||
		totals[0].Count >= maxPendingConsents ||
		totals[0].Size.Int64+int64(len(data)) > maxPendingConsentTotalBytes {
		return storage.ErrPendingConsentLimit
	}

	err = s.client.OAuthPendingConsent.Create().
		SetBrowserID(browserID).
		SetConsentID(consentID).
		SetData(data).
		SetSize(len(data)).
		SetExpiresAt(expiresAt).
		Exec(ctx)
	if ent.IsConstraintError(err) {
		return storage.ErrPendingConsentLimit
	}
	return err
}

// ConsumePendingConsent returns a held request and deletes it. Only the caller whose DELETE
// removes the row gets the data, so a consent page can be answered once.
func (s *Store) ConsumePendingConsent(ctx context.Context, browserID, consentID string) ([]byte, error) {
	row, err := s.client.OAuthPendingConsent.Query().
		Where(oauthpendingconsent.BrowserID(browserID), oauthpendingconsent.ConsentID(consentID)).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, storage.ErrPendingConsentNotFound
		}
		return nil, err
	}
	n, err := s.client.OAuthPendingConsent.Delete().Where(oauthpendingconsent.ID(row.ID)).Exec(ctx)
	if err != nil {
		return nil, err
	}
	if n == 0 || !row.ExpiresAt.After(time.Now()) {
		return nil, storage.ErrPendingConsentNotFound
	}
	return row.Data, nil
}
