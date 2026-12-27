// SPDX-FileCopyrightText: 2026 Justin Hammond
// SPDX-License-Identifier: MIT

package oauthsrv

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/giantswarm/mcp-oauth/server"
	"github.com/giantswarm/mcp-oauth/storage"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
)

// consentIDFieldRE extracts the pending request's ID from the consent page's hidden form field.
var consentIDFieldRE = regexp.MustCompile(`name="consent_id" value="([A-Za-z0-9_-]+)"`)

// getConsentPage requests authorization for query and returns the browser cookies and the consent
// ID a real browser would submit with its answer.
func getConsentPage(t *testing.T, client *http.Client, baseURL, query string) (cookies []*http.Cookie, consentID string) {
	t.Helper()
	resp, err := client.Get(baseURL + "/oauth/authorize?" + query)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NotEmpty(t, resp.Cookies())

	m := consentIDFieldRE.FindStringSubmatch(string(body))
	require.Len(t, m, 2, "expected the consent page, got: %s", body)
	return resp.Cookies(), m[1]
}

// answerConsent submits decision for consentID with the given browser cookies.
func answerConsent(t *testing.T, client *http.Client, baseURL, consentID, decision, origin string, cookies []*http.Cookie) *http.Response {
	t.Helper()
	form := url.Values{"consent_id": {consentID}, "decision": {decision}}
	req, err := http.NewRequest(http.MethodPost, baseURL+"/oauth/authorize", strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := client.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	return resp
}

// thirdPartyClientID/thirdPartyRedirectURI identify a dynamically-registered client used
// throughout these tests to stand in for "some third party that is not our first-party BFF".
const (
	thirdPartyClientID    = "third-party-app"
	thirdPartyClientName  = "Third Party App"
	thirdPartyRedirectURI = "https://93.184.216.34/callback"
)

// mountPublicURL uses a public IP literal, like thirdPartyRedirectURI: the library resolves every
// redirect host, and this suite runs without network access.
const mountPublicURL = "https://93.184.216.36"

// newMountTestService builds a fully assembled Service (upstream OIDC test server, ent-backed
// storage, key material) the same way oauthsrv_test.go's TestNew_SucceedsAndJWTModeActive
// does, then seeds the first-party BFF client and one third-party client for the consent-gate
// tests to exercise.
func newMountTestService(t *testing.T, registrationOpen bool) *Service {
	t.Helper()

	issuerURL, rootCAs := startUpstreamOIDC(t)
	entc := newTestEntClient(t)
	km, err := LoadOrCreateKeyMaterial(context.Background(), entc)
	require.NoError(t, err)
	st := newTestCombinedStore(t, entc)

	cfg := baseConfig(issuerURL, rootCAs, true)
	cfg.PublicURL = mountPublicURL
	cfg.RegistrationOpen = registrationOpen
	cfg.EnableClientManagement = true // production default (RFC 7592)

	svc, err := New(context.Background(), cfg, st, km, slog.New(slog.DiscardHandler))
	require.NoError(t, err)
	t.Cleanup(svc.Close)

	_, err = svc.SeedWebClient(context.Background())
	require.NoError(t, err)

	require.NoError(t, svc.srv.SaveClient(context.Background(), &storage.Client{
		ClientID:                thirdPartyClientID,
		ClientType:              storage.ClientTypePublic,
		RedirectURIs:            []string{thirdPartyRedirectURI},
		TokenEndpointAuthMethod: "none",
		GrantTypes:              []string{"authorization_code"},
		ResponseTypes:           []string{"code"},
		ClientName:              thirdPartyClientName,
		Scopes:                  []string{"openid"},
	}))

	return svc
}

// noRedirectClient stops following redirects so tests can inspect the redirect response
// itself (status + Location) rather than whatever it points at.
func noRedirectClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func bffAuthorizeQuery(t *testing.T) string {
	t.Helper()
	verifier := oauth2.GenerateVerifier()
	q := url.Values{
		"client_id":             {webClientID},
		"redirect_uri":          {mountPublicURL + "/auth/callback"},
		"response_type":         {"code"},
		"code_challenge":        {oauth2.S256ChallengeFromVerifier(verifier)},
		"code_challenge_method": {"S256"},
		"scope":                 {"openid"},
		"state":                 {"bff-state"},
	}
	return q.Encode()
}

func thirdPartyAuthorizeQuery(t *testing.T) string {
	t.Helper()
	verifier := oauth2.GenerateVerifier()
	q := url.Values{
		"client_id":             {thirdPartyClientID},
		"redirect_uri":          {thirdPartyRedirectURI},
		"response_type":         {"code"},
		"code_challenge":        {oauth2.S256ChallengeFromVerifier(verifier)},
		"code_challenge_method": {"S256"},
		"scope":                 {"openid"},
		"state":                 {"third-party-state"},
	}
	return q.Encode()
}

func startMountTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	newMountTestService(t, false).Mount(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts
}

func TestMount_WebClientBypassesConsent(t *testing.T) {
	ts := startMountTestServer(t)

	resp, err := noRedirectClient().Get(ts.URL + "/oauth/authorize?" + bffAuthorizeQuery(t))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusFound, resp.StatusCode, "docstore-web should be redirected upstream, not shown a consent page")
	loc, err := resp.Location()
	require.NoError(t, err)
	require.Equal(t, "localhost", loc.Hostname(), "the redirect must go to the upstream IdP, not back with an error: %s", loc)
}

func TestMount_ThirdPartyClientSeesConsentPage(t *testing.T) {
	ts := startMountTestServer(t)

	resp, err := noRedirectClient().Get(ts.URL + "/oauth/authorize?" + thirdPartyAuthorizeQuery(t))
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Contains(t, string(body), thirdPartyClientName)
	require.Contains(t, string(body), thirdPartyRedirectURI)
}

func TestMount_ApprovalRedirectsUpstreamOnce(t *testing.T) {
	ts := startMountTestServer(t)
	client := noRedirectClient()
	cookies, id := getConsentPage(t, client, ts.URL, thirdPartyAuthorizeQuery(t))

	resp := answerConsent(t, client, ts.URL, id, "approve", mountPublicURL, cookies)
	require.Contains(t, []int{http.StatusFound, http.StatusSeeOther}, resp.StatusCode)
	loc, err := resp.Location()
	require.NoError(t, err)
	require.Equal(t, "localhost", loc.Hostname(), "approval must lead to the upstream IdP: %s", loc)

	resp = answerConsent(t, client, ts.URL, id, "approve", "", cookies)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode, "a consent page can be answered once")
}

func TestMount_DenialReturnsToClientWithoutCode(t *testing.T) {
	ts := startMountTestServer(t)
	client := noRedirectClient()
	cookies, id := getConsentPage(t, client, ts.URL, thirdPartyAuthorizeQuery(t))

	resp := answerConsent(t, client, ts.URL, id, "deny", "", cookies)
	loc, err := resp.Location()
	require.NoError(t, err)
	require.Equal(t, "93.184.216.34", loc.Hostname())
	require.Equal(t, "access_denied", loc.Query().Get("error"))
	require.Empty(t, loc.Query().Get("code"))
}

func TestMount_ForgedApprovalIsRefused(t *testing.T) {
	ts := startMountTestServer(t)
	client := noRedirectClient()

	_, id := getConsentPage(t, client, ts.URL, thirdPartyAuthorizeQuery(t))
	otherBrowser, _ := getConsentPage(t, client, ts.URL, thirdPartyAuthorizeQuery(t))
	require.Equal(t, http.StatusBadRequest, answerConsent(t, client, ts.URL, id, "approve", "", nil).StatusCode, "no browser cookie")
	require.Equal(t, http.StatusBadRequest, answerConsent(t, client, ts.URL, id, "approve", "", otherBrowser).StatusCode, "another browser's cookie")

	cookies, id := getConsentPage(t, client, ts.URL, thirdPartyAuthorizeQuery(t))
	require.Equal(t, http.StatusForbidden,
		answerConsent(t, client, ts.URL, id, "approve", "https://attacker.example.com", cookies).StatusCode, "cross-origin post")
}

func TestTrustedWebClient(t *testing.T) {
	require.Equal(t, []server.TrustedClient{{
		ClientID: "docstore-web", RedirectURIs: []string{"https://docs.example.com/auth/callback"},
	}}, trustedWebClient("https://docs.example.com"))

	for _, local := range []string{
		"http://docs.example.com", "http://localhost:8080", "https://localhost:8443", "https://LOCALHOST.",
		"https://docs.localhost", "https://127.0.0.1", "https://[::1]:8443", "https://0.0.0.0",
	} {
		require.Empty(t, trustedWebClient(local), local)
	}
}

// TestNew_LocalPublicURLStarts proves the library accepts the server on development URLs, where a
// trusted web client would make it refuse to start.
func TestNew_LocalPublicURLStarts(t *testing.T) {
	for _, publicURL := range []string{"https://localhost:8443", "https://127.0.0.1:8443", "https://docs.localhost"} {
		issuerURL, rootCAs := startUpstreamOIDC(t)
		entc := newTestEntClient(t)
		km, err := LoadOrCreateKeyMaterial(context.Background(), entc)
		require.NoError(t, err)
		cfg := baseConfig(issuerURL, rootCAs, true)
		cfg.PublicURL = publicURL
		svc, err := New(context.Background(), cfg, newTestCombinedStore(t, entc), km, slog.New(slog.DiscardHandler))
		require.NoError(t, err, publicURL)
		svc.Close()
	}
}

func TestMount_WellKnownMetadataPassesThrough(t *testing.T) {
	svc := newMountTestService(t, false)
	mux := http.NewServeMux()
	svc.Mount(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	for _, path := range []string{"/.well-known/oauth-authorization-server", "/.well-known/openid-configuration"} {
		resp, err := http.Get(ts.URL + path)
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, json.NewDecoder(resp.Body).Decode(&doc))
		resp.Body.Close()

		require.Equal(t, http.StatusOK, resp.StatusCode, "path=%s", path)
		require.Equal(t, mountPublicURL, doc["issuer"], "path=%s", path)
		methods, _ := doc["code_challenge_methods_supported"].([]any)
		require.Contains(t, methods, "S256", "path=%s", path)
	}

	resp, err := http.Get(ts.URL + "/.well-known/jwks.json")
	require.NoError(t, err)
	defer resp.Body.Close()
	var jwks struct {
		Keys []map[string]any `json:"keys"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&jwks))
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Len(t, jwks.Keys, 1)
}

func TestMount_RegisterPassesThroughInOpenMode(t *testing.T) {
	svc := newMountTestService(t, true)
	mux := http.NewServeMux()
	svc.Mount(mux)
	ts := httptest.NewServer(mux)
	defer ts.Close()

	// A public IP literal (rather than a hostname) is used deliberately: RegisterClientV2
	// performs strict DNS resolution of redirect_uri hostnames (rejecting ones that fail to
	// resolve, or resolve to a private address), and this test suite runs with no network
	// access by design (see CLAUDE.md) — an IP literal needs no DNS lookup and so is
	// validated the same way regardless of network availability.
	body := strings.NewReader(`{"redirect_uris":["https://93.184.216.34/callback"],"client_name":"New Client"}`)
	resp, err := http.Post(ts.URL+"/oauth/register", "application/json", body)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Contains(t, []int{http.StatusOK, http.StatusCreated}, resp.StatusCode)

	// With client management enabled (production default), DCR responses carry the RFC 7592
	// fields so a client can manage/delete its own registration instead of orphaning a new
	// one on every re-register.
	var reg map[string]any
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&reg))
	require.NotEmpty(t, reg["client_id"])
	require.NotZero(t, reg["client_id_issued_at"])
	require.NotEmpty(t, reg["registration_access_token"], "RFC 7592 registration_access_token must be present")
	require.NotEmpty(t, reg["registration_client_uri"], "RFC 7592 registration_client_uri must be present")
}
