package tui

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"time"

	"golang.org/x/oauth2"
)

const nativeRedirect = "http://127.0.0.1:58429/"

func nativeTokenSource(profile nativeDiagnosticsProfile) (func(context.Context, *oauth2.Token) (*oauth2.Token, error), error) {
	roots, err := nativeDiagnosticsRoots(profile.IssuerCA)
	if err != nil {
		return nil, err
	}
	browser := profile.BrowserCommand
	var args []string
	if browser == "" {
		switch runtime.GOOS {
		case "darwin":
			browser = "open"
		case "windows":
			browser, args = "rundll32", []string{"url.dll,FileProtocolHandler"}
		default:
			browser = "xdg-open"
		}
	}
	browser, err = exec.LookPath(browser)
	if err != nil {
		return nil, errors.New("The local diagnostics browser launcher is unavailable.")
	}
	transport := &http.Transport{
		TLSClientConfig:     &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 5 * time.Second,
		IdleConnTimeout:     30 * time.Second,
	}
	client := &http.Client{Transport: transport, Timeout: 12 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	config := oauth2.Config{
		ClientID: "ok2", RedirectURL: nativeRedirect, Scopes: []string{"openid"},
		Endpoint: oauth2.Endpoint{
			AuthURL:   profile.Issuer + "/protocol/openid-connect/auth",
			TokenURL:  profile.Issuer + "/protocol/openid-connect/token",
			AuthStyle: oauth2.AuthStyleInParams,
		},
	}
	return func(ctx context.Context, current *oauth2.Token) (*oauth2.Token, error) {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, client)
		if current != nil {
			expiring := *current
			expiring.Expiry = time.Unix(1, 0)
			return config.TokenSource(ctx, &expiring).Token()
		}
		state, verifier := oauth2.GenerateVerifier(), oauth2.GenerateVerifier()
		authURL := config.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
		code, err := nativeAuthorizationCode(ctx, state, func() error {
			cmd := exec.CommandContext(ctx, browser, append(args, authURL)...)
			cmd.WaitDelay = 2 * time.Second
			if err := cmd.Start(); err != nil {
				return err
			}
			go func() { _ = cmd.Wait() }()
			return nil
		})
		if err != nil {
			return nil, err
		}
		return config.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	}, nil
}

func nativeAuthorizationCode(ctx context.Context, state string, openBrowser func() error) (string, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:58429")
	if err != nil {
		return "", err
	}
	defer listener.Close()
	codes := make(chan string, 1)
	server := &http.Server{ReadHeaderTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, MaxHeaderBytes: 8192}
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q := r.URL.Query()
		if r.Method != http.MethodGet || r.Host != "127.0.0.1:58429" || r.URL.Path != "/" ||
			r.URL.RawPath != "" || len(q["state"]) != 1 || q.Get("state") != state {
			http.Error(w, "Invalid diagnostics sign-in callback.", http.StatusBadRequest)
			return
		}
		code := q.Get("code")
		if len(q["code"]) != 1 || code == "" || len(code) > 4096 || q.Has("error") {
			http.Error(w, "Diagnostics sign-in was not completed.", http.StatusBadRequest)
			code = ""
		} else {
			w.Write([]byte("Diagnostics sign-in received. Return to OK2."))
		}
		select {
		case codes <- code:
		default:
		}
	})
	defer server.Close()
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	if err := openBrowser(); err != nil {
		return "", err
	}
	select {
	case err := <-served:
		return "", err
	case <-ctx.Done():
		return "", ctx.Err()
	case code := <-codes:
		if code == "" {
			return "", errors.New("The diagnostics authorization code was not received.")
		}
		return code, nil
	}
}
