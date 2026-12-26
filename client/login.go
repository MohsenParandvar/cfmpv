package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// oauthClientID is the ID of a public (PKCE) OAuth client registered at
// Cloudflare with the redirect URL below. Set it at build time:
//
//	go build -ldflags "-X main.oauthClientID=..." ./client
//
// Without it the app asks for an API token instead.
var oauthClientID string

const (
	oauthRedirectAddr = "localhost:53682"
	oauthRedirect     = "http://" + oauthRedirectAddr + "/callback"
	oauthScopes       = "workers-scripts.write account-settings.read"
	loginTimeout      = 5 * time.Minute
)

var oauthBase = "https://dash.cloudflare.com/oauth2"

// tokenPageURL opens Cloudflare's "create token" page with the two needed
// permissions already selected.
func tokenPageURL() *url.URL {
	q := url.Values{
		"permissionGroupKeys": {`[{"key":"workers_scripts","type":"edit"},{"key":"account_settings","type":"read"}]`},
		"accountId":           {"*"},
		"zoneId":              {"all"},
		"name":                {"cfmpv"},
	}
	return &url.URL{Scheme: "https", Host: "dash.cloudflare.com", Path: "/profile/api-tokens", RawQuery: q.Encode()}
}

func randomString() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // never fails
	return base64.RawURLEncoding.EncodeToString(b)
}

// oauthLogin runs the authorization code flow with PKCE: it opens the browser,
// waits for the redirect on localhost and returns an access token.
func oauthLogin(ctx context.Context, clientID string, open func(*url.URL) error) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, loginTimeout)
	defer cancel()

	listener, err := net.Listen("tcp", oauthRedirectAddr)
	if err != nil {
		return "", fmt.Errorf("could not listen for the login reply: %w", err)
	}
	verifier, state := randomString(), randomString()
	type reply struct {
		code string
		err  error
	}
	replies := make(chan reply, 1)
	srv := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/callback" || q.Get("state") != state {
			http.Error(w, "Unexpected request", http.StatusBadRequest)
			return
		}
		res := reply{code: q.Get("code")}
		if res.code == "" {
			res.err = fmt.Errorf("login was not approved: %s", q.Get("error"))
		}
		_, _ = io.WriteString(w, "Done. You can close this tab and return to cfmpv.")
		select {
		case replies <- res:
		default:
		}
	})}
	go func() { _ = srv.Serve(listener) }()
	defer func() {
		sctx, done := context.WithTimeout(context.Background(), time.Second)
		defer done()
		_ = srv.Shutdown(sctx)
	}()

	challenge := sha256.Sum256([]byte(verifier))
	authURL, err := url.Parse(oauthBase + "/auth?" + url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {oauthRedirect},
		"scope":                 {oauthScopes},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}.Encode())
	if err != nil {
		return "", err
	}
	if err := open(authURL); err != nil {
		return "", fmt.Errorf("could not open the browser: %w", err)
	}

	var res reply
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case res = <-replies:
	}
	if res.err != nil {
		return "", res.err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, oauthBase+"/token", strings.NewReader(url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {res.code},
		"redirect_uri":  {oauthRedirect},
		"code_verifier": {verifier},
	}.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	httpRes, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer httpRes.Body.Close()
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(httpRes.Body, 1<<20)).Decode(&token); err != nil || token.AccessToken == "" {
		return "", errors.New("Cloudflare did not return a token (" + httpRes.Status + ")")
	}
	return token.AccessToken, nil
}
