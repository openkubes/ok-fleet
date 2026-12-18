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
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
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
	Expired      State = "List expired"
	Missing      State = "API route unavailable"
	Cancelled    State = "Cancelled"
)

type Result struct {
	State   State
	Version string
}

type Client struct {
	endpoint  url.URL
	routes    routes
	custom    []resource.CustomKey
	http      *http.Client
	transport *http.Transport
	limiter   *rate.Limiter
}

func New(m fleet.Material, custom ...resource.CustomKey) (*Client, error) {
	endpoint, config, err := targetConfig(m)
	if err != nil {
		return nil, err
	}
	custom = slices.Clone(custom)
	for _, key := range custom {
		if !key.Valid() {
			return nil, errors.New("An invalid custom resource was configured.")
		}
	}
	paths := routes{
		version:     endpoint.Path + "/version",
		nodes:       endpoint.Path + "/api/v1/nodes",
		deployments: endpoint.Path + "/apis/apps/v1/deployments",
	}
	transport, auth, err := targetTransport(config)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Transport:     readPolicy{origin: *endpoint, routes: paths, explorer: true, custom: custom, next: auth},
		CheckRedirect: rejectRedirect,
		Timeout:       Timeout,
	}
	return &Client{
		endpoint: *endpoint, routes: paths, custom: custom, http: client, transport: transport, limiter: rate.NewLimiter(2, 4),
	}, nil
}

func targetConfig(m fleet.Material) (*url.URL, *rest.Config, error) {
	endpoint, err := url.Parse(m.Server)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" ||
		endpoint.User != nil || endpoint.RawQuery != "" || endpoint.RawPath != "" || endpoint.Fragment != "" {
		return nil, nil, errors.New("The configured HTTPS endpoint is invalid.")
	}
	if len(validation.IsDNS1123Label(m.Namespace)) != 0 {
		return nil, nil, errors.New("The configured namespace is invalid.")
	}
	config := &rest.Config{
		Host:        m.Server,
		BearerToken: m.Token,
		TLSClientConfig: rest.TLSClientConfig{
			CAData: m.CA, CertData: m.Certificate, KeyData: m.Key, ServerName: m.TLSServerName,
		},
	}
	return endpoint, config, nil
}

func rejectRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func targetTransport(config *rest.Config) (*http.Transport, http.RoundTripper, error) {
	tlsConfig, err := rest.TLSConfigFor(config)
	if err != nil {
		return nil, nil, errors.New("The configured CA or client certificate and key are invalid.")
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
		return nil, nil, errors.New("The configured authentication settings could not be used.")
	}
	return transport, auth, nil
}

func (c *Client) Close() { c.transport.CloseIdleConnections() }

func (c *Client) Probe(ctx context.Context) Result {
	var info version.Info
	if state := c.get(ctx, c.routes.version, "", maxVersionResponse, &info); state != Responded {
		return Result{State: state}
	}
	if len(info.GitVersion) > 128 {
		return Result{State: Unexpected}
	}
	if _, err := kubever.ParseSemantic(info.GitVersion); err != nil {
		return Result{State: Unexpected}
	}
	return Result{State: Responded, Version: info.GitVersion}
}

func (c *Client) get(ctx context.Context, route, query string, limit int64, into any) State {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	if err := c.limiter.Wait(ctx); err != nil {
		if ctx.Err() == nil {
			return Throttled
		}
		return transportState(ctx, err)
	}
	endpoint := c.endpoint
	endpoint.Path, endpoint.RawQuery = route, query
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return Unexpected
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return transportState(ctx, err)
	}
	defer resp.Body.Close()

	if state := responseState(resp.StatusCode); state != Responded {
		return state
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return transportState(ctx, err)
	}
	if int64(len(data)) > limit || json.Unmarshal(data, into) != nil {
		return Unexpected
	}
	return Responded
}

func responseState(code int) State {
	switch {
	case code == http.StatusUnauthorized:
		return Unauthorized
	case code == http.StatusForbidden:
		return Forbidden
	case code == http.StatusNotFound:
		return Missing
	case code == http.StatusGone:
		return Expired
	case code == http.StatusTooManyRequests:
		return Throttled
	case code >= 500:
		return Unavailable
	case code >= 300 && code < 400:
		return Redirect
	case code != http.StatusOK:
		return Unexpected
	}
	return Responded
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
