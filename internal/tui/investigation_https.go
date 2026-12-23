package tui

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/openkubes/ok-fleet/internal/resource"
)

const investigationTimeout = 300 * time.Second

// An approved native UAM integration must supply both checks. bearer must
// honor ctx and retrieve a current diagnostics-audience credential for this
// exact binding without changing the session.
type investigationIdentity interface {
	bind(investigationSelection) (investigationBinding, bool)
	bearer(context.Context, investigationSelection, investigationBinding) (string, error)
}

type investigationHTTPS struct {
	identity investigationIdentity
	endpoint string
	timeout  time.Duration
	client   http.Client
}

// The production CLI does not construct this until UAM qualifies the identity
// and private route. Roots belong to the approved route.
func newInvestigationHTTPS(origin string, roots *x509.CertPool, identity investigationIdentity) (*investigationHTTPS, error) {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil ||
		(parsed.Path != "" && parsed.Path != "/") || parsed.RawPath != "" || parsed.ForceQuery ||
		parsed.RawQuery != "" || strings.Contains(origin, "#") || roots == nil || identity == nil {
		return nil, errors.New("The private diagnostics route or identity is invalid.")
	}
	parsed.Path = "/v1/investigate_workload"
	return &investigationHTTPS{
		identity: identity,
		endpoint: parsed.String(),
		timeout:  investigationTimeout,
		client: http.Client{
			// A dedicated transport has no environment proxy or Kubernetes credentials.
			Transport: &http.Transport{
				TLSClientConfig:        &tls.Config{RootCAs: roots.Clone(), MinVersion: tls.VersionTLS12},
				TLSHandshakeTimeout:    5 * time.Second,
				MaxResponseHeaderBytes: 32 << 10,
				MaxConnsPerHost:        1,
				IdleConnTimeout:        30 * time.Second,
			},
			Timeout: investigationTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (c *investigationHTTPS) bind(selection investigationSelection) (investigationBinding, bool) {
	return c.identity.bind(selection)
}

func (c *investigationHTTPS) investigate(ctx context.Context, selection investigationSelection, binding investigationBinding) (investigationResponse, error) {
	denied := errors.New("The diagnostics identity or target is unavailable.")
	if ctx.Err() != nil || !c.matches(selection, binding) {
		return investigationResponse{}, denied
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	token, err := c.identity.bearer(ctx, selection, binding)
	if err != nil || ctx.Err() != nil || !c.matches(selection, binding) || !validInvestigationBearer(token) {
		return investigationResponse{}, denied
	}
	body, err := json.Marshal(binding.target)
	if err != nil {
		return investigationResponse{}, errors.New("The diagnostics request is invalid.")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body))
	if err != nil {
		return investigationResponse{}, errors.New("The diagnostics request is invalid.")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")

	response, err := c.client.Do(request)
	if err != nil {
		return investigationResponse{}, errors.New("The private diagnostics request failed.")
	}
	defer response.Body.Close()
	mediaType, _, err := mime.ParseMediaType(response.Header.Get("Content-Type"))
	ids := response.Header.Values("X-Invocation-Id")
	if err != nil || mediaType != "application/json" || len(ids) != 1 ||
		len(ids[0]) > 128 || strings.TrimSpace(ids[0]) == "" ||
		response.StatusCode >= 300 && response.StatusCode < 400 ||
		response.ContentLength > maxInvestigationResponse {
		return investigationResponse{}, errors.New("The diagnostics response is invalid.")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxInvestigationResponse+1))
	if err != nil || len(data) > maxInvestigationResponse || ctx.Err() != nil || !c.matches(selection, binding) {
		return investigationResponse{}, errors.New("The diagnostics response could not be accepted.")
	}
	return investigationResponse{status: response.StatusCode, invocationID: ids[0], body: data}, nil
}

func (c *investigationHTTPS) matches(selection investigationSelection, binding investigationBinding) bool {
	current, ok := c.bind(selection)
	return ok && current == binding && selection.kind == resource.Deployments && binding.session != "" && binding.target.Cluster != "" &&
		selection.key.UID != "" && binding.target.Namespace != "" && binding.target.Namespace == selection.key.Namespace &&
		binding.target.Workload != "" && binding.target.Workload == selection.key.Name
}

func validInvestigationBearer(token string) bool {
	if token == "" || len(token) > 16<<10 {
		return false
	}
	for i := 0; i < len(token); i++ {
		switch b := token[i]; {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9',
			b == '-', b == '.', b == '_', b == '~', b == '+', b == '/', b == '=':
		default:
			return false
		}
	}
	return true
}
