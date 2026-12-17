package kube

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"golang.org/x/time/rate"
	kubever "k8s.io/apimachinery/pkg/util/version"
	"k8s.io/apimachinery/pkg/version"
	"k8s.io/client-go/rest"
)

const Timeout = 5 * time.Second

const maxVersionResponse = 64 << 10

type State string

const (
	Responded    State = "API responded"
	Unauthorized State = "Unauthorized"
	Forbidden    State = "Forbidden"
	Throttled    State = "Rate limited"
	Unavailable  State = "API unavailable"
	TimedOut     State = "Timed out"
	Offline      State = "Offline"
	TLSRejected  State = "TLS rejected"
	Redirect     State = "Redirect rejected"
	Unexpected   State = "Unexpected response"
	Cancelled    State = "Cancelled"
)

type Result struct {
	State   State
	Version string
}

type Client struct {
	endpoint  url.URL
	http      *http.Client
	transport *http.Transport
	limiter   *rate.Limiter
}

func New(m fleet.Material) (*Client, error) {
	endpoint, err := url.Parse(m.Server)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.RawPath != "" || endpoint.Fragment != "" {
		return nil, errors.New("The reviewed HTTPS endpoint is invalid.")
	}
	endpoint.Path += "/version"
	config := &rest.Config{
		Host:        m.Server,
		BearerToken: m.Token,
		TLSClientConfig: rest.TLSClientConfig{
			CAData: m.CA, CertData: m.Certificate, KeyData: m.Key, ServerName: m.TLSServerName,
		},
	}
	tlsConfig, err := rest.TLSConfigFor(config)
	if err != nil {
		return nil, errors.New("The reviewed CA or client certificate and key are invalid.")
	}
	if tlsConfig == nil {
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	// Own the transport and credential wrappers per target. In particular,
	// leave Proxy unset so environment and kubeconfig proxies cannot route it.
	dialer := &net.Dialer{Timeout: Timeout}
	transport := &http.Transport{
		DialContext: dialer.DialContext, ForceAttemptHTTP2: true,
		TLSClientConfig: tlsConfig, TLSHandshakeTimeout: Timeout,
		ResponseHeaderTimeout: Timeout, MaxResponseHeaderBytes: 32 << 10,
		MaxConnsPerHost: 1, MaxIdleConnsPerHost: 1, IdleConnTimeout: 30 * time.Second,
	}
	auth, err := rest.HTTPWrappersForConfig(config, transport)
	if err != nil {
		return nil, errors.New("The reviewed authentication settings could not be used.")
	}
	client := &http.Client{
		Transport: versionOnly{endpoint: *endpoint, next: auth},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Timeout: Timeout,
	}
	return &Client{
		endpoint: *endpoint, http: client, transport: transport, limiter: rate.NewLimiter(2, 4),
	}, nil
}

func (c *Client) Close() { c.transport.CloseIdleConnections() }

func (c *Client) Probe(ctx context.Context) Result {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	if err := c.limiter.Wait(ctx); err != nil {
		if ctx.Err() == nil {
			return Result{State: Throttled}
		}
		return Result{State: transportState(ctx, err)}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint.String(), nil)
	if err != nil {
		return Result{State: Unexpected}
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return Result{State: transportState(ctx, err)}
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return Result{State: Unauthorized}
	case resp.StatusCode == http.StatusForbidden:
		return Result{State: Forbidden}
	case resp.StatusCode == http.StatusTooManyRequests:
		return Result{State: Throttled}
	case resp.StatusCode >= 500:
		return Result{State: Unavailable}
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return Result{State: Redirect}
	case resp.StatusCode != http.StatusOK:
		return Result{State: Unexpected}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxVersionResponse+1))
	if err != nil {
		return Result{State: transportState(ctx, err)}
	}
	var info version.Info
	if len(data) > maxVersionResponse || json.Unmarshal(data, &info) != nil || len(info.GitVersion) > 128 {
		return Result{State: Unexpected}
	}
	if _, err := kubever.ParseSemantic(info.GitVersion); err != nil {
		return Result{State: Unexpected}
	}
	return Result{State: Responded, Version: info.GitVersion}
}

func transportState(ctx context.Context, err error) State {
	var network net.Error
	var verification *tls.CertificateVerificationError
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		return Cancelled
	case errors.Is(ctx.Err(), context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return TimedOut
	case errors.As(err, &verification):
		return TLSRejected
	default:
		return Offline
	}
}

// versionOnly runs before credential wrappers. All requests in WP01 must
// match a single HTTPS version URL, without queries, overrides, or upgrades.
type versionOnly struct {
	endpoint url.URL
	next     http.RoundTripper
}

func (g versionOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL
	if req.Method != http.MethodGet || u == nil || u.Opaque != "" || u.User != nil ||
		u.Scheme != g.endpoint.Scheme || u.Host != g.endpoint.Host ||
		u.Path != g.endpoint.Path || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.RawFragment != "" || req.Host != "" && req.Host != g.endpoint.Host ||
		req.RequestURI != "" || req.Body != nil && req.Body != http.NoBody ||
		req.Close || len(req.TransferEncoding) != 0 || len(req.Trailer) != 0 {
		return nil, errors.New("request outside the read-only version policy")
	}
	for name := range req.Header {
		if !strings.EqualFold(name, "Accept") {
			return nil, errors.New("header outside the read-only version policy")
		}
	}
	return g.next.RoundTrip(req)
}
