package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// Config selects one optional provider. There is no automatic fallback to
// another provider or model.
type Config struct {
	Provider string // "none" (default), "ollama", "anthropic"
	Model    string
	Endpoint string // ollama: loopback URL (default http://127.0.0.1:11434)
	KeyEnv   string // anthropic: name of the environment variable holding the key
	Share    Level
}

const (
	DefaultAnthropicModel = "claude-opus-5-5"
	DefaultOllamaEndpoint = "http://127.0.0.1:11434"
	DefaultKeyEnv         = "ANTHROPIC_API_KEY"
	maxAnswerBytes        = 1 << 20
	requestTimeout        = 3 * time.Minute
)

// Provider explains one bundle.
type Provider interface {
	Name() string        // e.g. "ollama qwen3:4b (127.0.0.1)"
	Destination() string // where the bundle goes, shown before sending
	Remote() bool        // the bundle leaves the workstation
	Explain(ctx context.Context, b Bundle) (string, error)
}

// New validates cfg and returns its provider, or nil for "none".
func New(cfg Config) (Provider, error) {
	switch cfg.Provider {
	case "", "none":
		return nil, nil
	case "ollama":
		if cfg.Model == "" {
			return nil, errors.New("--ai-model is required for ollama")
		}
		ep := cfg.Endpoint
		if ep == "" {
			ep = DefaultOllamaEndpoint
		}
		u, err := url.Parse(ep)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.User != nil || u.Path != "" && u.Path != "/" || u.RawQuery != "" {
			return nil, errors.New("--ai-endpoint must be a plain http(s)://host:port URL")
		}
		if !loopback(u.Hostname()) {
			return nil, errors.New("ollama is loopback-only; reach an in-cluster Ollama through a local port-forward")
		}
		return &ollama{base: u.Scheme + "://" + u.Host, model: cfg.Model, http: restrictedClient(u.Host, u.Scheme, "/api/chat")}, nil
	case "anthropic":
		env := cfg.KeyEnv
		if env == "" {
			env = DefaultKeyEnv
		}
		key := os.Getenv(env)
		if key == "" {
			return nil, fmt.Errorf("the anthropic API key environment variable %s is not set", env)
		}
		model := cfg.Model
		if model == "" {
			model = DefaultAnthropicModel
		}
		return newAnthropic(key, model, "https://api.anthropic.com", nil), nil
	}
	return nil, fmt.Errorf("unknown AI provider %q (none, ollama, anthropic)", cfg.Provider)
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// egress allows exactly one scheme, host and path with POST: no redirects, no
// proxy environment, nothing else.
type egress struct {
	scheme, host, path string
	next               http.RoundTripper
}

func (e egress) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != http.MethodPost || r.URL.Scheme != e.scheme || r.URL.Host != e.host || r.URL.Path != e.path || r.URL.User != nil {
		return nil, fmt.Errorf("AI egress outside the configured endpoint: %s %s://%s%s", r.Method, r.URL.Scheme, r.URL.Host, r.URL.Path)
	}
	return e.next.RoundTrip(r)
}

func restrictedClient(host, scheme, path string) *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	return &http.Client{
		Timeout:       requestTimeout,
		Transport:     egress{scheme: scheme, host: host, path: path, next: t},
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirects are not followed") },
	}
}

// ----- Ollama (loopback) -----

type ollama struct {
	base, model string
	http        *http.Client
}

func (o *ollama) Name() string        { return "ollama " + o.model }
func (o *ollama) Destination() string { return o.base + "/api/chat (loopback)" }
func (o *ollama) Remote() bool        { return false }

func (o *ollama) Explain(ctx context.Context, b Bundle) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"model": o.model, "stream": false,
		"messages": []map[string]string{{"role": "system", "content": System}, {"role": "user", "content": b.JSON()}},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.base+"/api/chat", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := o.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes+1))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ollama answered HTTP %d", resp.StatusCode)
	}
	if len(data) > maxAnswerBytes {
		return "", errors.New("ollama answer exceeds 1 MiB")
	}
	var out struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	}
	if json.Unmarshal(data, &out) != nil || strings.TrimSpace(out.Message.Content) == "" {
		return "", errors.New("ollama returned no answer")
	}
	return out.Message.Content, nil
}

// ----- Anthropic (official Go SDK, pinned) -----

type anthropicProvider struct {
	model, base string
	client      anthropic.Client
}

// newAnthropic builds the SDK client on the restricted egress transport. base
// and extra are overridable only in tests.
func newAnthropic(key, model, base string, extra *http.Client) *anthropicProvider {
	u, _ := url.Parse(base)
	hc := extra
	if hc == nil {
		hc = restrictedClient(u.Host, u.Scheme, "/v1/messages")
	}
	return &anthropicProvider{model: model, base: base, client: anthropic.NewClient(
		option.WithAPIKey(key), option.WithBaseURL(base), option.WithHTTPClient(hc), option.WithMaxRetries(2),
	)}
}

func (a *anthropicProvider) Name() string        { return "anthropic " + a.model }
func (a *anthropicProvider) Destination() string { return a.base + "/v1/messages (remote)" }
func (a *anthropicProvider) Remote() bool        { return true }

func (a *anthropicProvider) Explain(ctx context.Context, b Bundle) (string, error) {
	adaptive := anthropic.ThinkingConfigAdaptiveParam{}
	msg, err := a.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:        a.model,
		MaxTokens:    16000,
		Thinking:     anthropic.ThinkingConfigParamUnion{OfAdaptive: &adaptive},
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffortMedium},
		System:       []anthropic.TextBlockParam{{Text: System}},
		Messages:     []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(b.JSON()))},
	})
	if err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			return "", fmt.Errorf("anthropic answered HTTP %d", apiErr.StatusCode)
		}
		return "", err
	}
	if msg.StopReason == anthropic.StopReasonRefusal {
		return "", fmt.Errorf("the model declined to answer (%s)", firstNonEmpty(string(msg.StopDetails.Category), "no category"))
	}
	var text strings.Builder
	for _, block := range msg.Content {
		if t, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	if strings.TrimSpace(text.String()) == "" {
		return "", errors.New("anthropic returned no answer")
	}
	return text.String(), nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
