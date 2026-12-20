package kube

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
	"golang.org/x/time/rate"
	"k8s.io/apimachinery/pkg/util/validation"
)

// Byte budgets, enforced before/while decoding (ADR-002 §4). A LIST page is
// capped before decode; a watch connection is capped as it streams; a single
// watch object beyond the cap is dropped rather than applied.
const (
	listPageBytes  int64 = 2 << 20  // 2 MiB per LIST page
	watchConnBytes int64 = 16 << 20 // 16 MiB per watch connection, then reconnect
	objectBytes          = 256 << 10
	listTimeout          = 10 * time.Second
	scrapeBytes    int64 = 8 << 20 // 8 MiB per virt-handler metrics response
	scrapeLine           = 64 << 10
)

// WatchClient is a hand-driven, byte-capped list+watch client over the Run 5/6
// transport, guarded by the watcher read policy. It uses no client-go informer,
// reflector or clientset, so WatchList (sendInitialEvents) is never engaged; the
// policy additionally denies those params.
type WatchClient struct {
	endpoint  url.URL
	version   string
	http      *http.Client
	transport interface{ CloseIdleConnections() }
	limiter   *rate.Limiter
}

// NewWatchClient builds a watcher-scoped client. It has no overall client timeout
// because watches are long-lived; header receipt and dialing stay bounded by the
// transport, and each watch is bounded by its timeoutSeconds and the caller ctx.
func NewWatchClient(m fleet.Material) (*WatchClient, error) {
	endpoint, config, err := targetConfig(m)
	if err != nil {
		return nil, err
	}
	version := endpoint.Path + "/version"
	transport, auth, err := targetTransport(config)
	if err != nil {
		return nil, err
	}
	policy := readPolicy{origin: *endpoint, routes: routes{version: version}, watcher: true, next: auth}
	client := &http.Client{Transport: policy, CheckRedirect: rejectRedirect}
	return &WatchClient{endpoint: *endpoint, version: version, http: client, transport: transport, limiter: rate.NewLimiter(2, 4)}, nil
}

func (c *WatchClient) Close() { c.transport.CloseIdleConnections() }

func (c *WatchClient) collectionPath(d resource.Definition, namespace string) (string, bool) {
	root := c.endpoint.Path + definitionRoot(d)
	if d.Namespaced && namespace != "" {
		if len(validation.IsDNS1123Label(namespace)) != 0 {
			return "", false
		}
		root += "/namespaces/" + namespace
	}
	return root + "/" + d.Plural, true
}

type listEnvelope struct {
	Metadata struct {
		ResourceVersion string `json:"resourceVersion"`
		Continue        string `json:"continue"`
	} `json:"metadata"`
	Items []json.RawMessage `json:"items"`
}

// List performs a bounded, paginated collection list. It returns the list's
// resourceVersion (from the first page — consistent across the paginated list),
// whether the read was complete (false when a page or item budget truncated it),
// and the terminal State. Each item is passed to fn.
func (c *WatchClient) List(ctx context.Context, d resource.Definition, namespace string, maxPages, maxItems int, fn func(json.RawMessage) error) (rv string, complete bool, state State) {
	return c.list(ctx, d, namespace, "", maxPages, maxItems, fn)
}

// ListLabeled is List with a label selector. The watcher policy admits a selector
// only where it is allowlisted (the virt-launcher Pod metrics).
func (c *WatchClient) ListLabeled(ctx context.Context, d resource.Definition, selector string, maxPages, maxItems int, fn func(json.RawMessage) error) (string, bool, State) {
	return c.list(ctx, d, "", selector, maxPages, maxItems, fn)
}

func (c *WatchClient) list(ctx context.Context, d resource.Definition, namespace, selector string, maxPages, maxItems int, fn func(json.RawMessage) error) (rv string, complete bool, state State) {
	path, ok := c.collectionPath(d, namespace)
	if !ok {
		return "", false, Forbidden
	}
	var cont string
	items := 0
	for page := 0; page < maxPages; page++ {
		vals := url.Values{"limit": {pageLimit}}
		if selector != "" {
			vals.Set("labelSelector", selector)
		}
		if cont != "" {
			vals.Set("continue", cont)
		}
		var env listEnvelope
		if st := c.getInto(ctx, path, vals.Encode(), listPageBytes, &env); st != Responded {
			return "", false, st
		}
		if page == 0 {
			rv = env.Metadata.ResourceVersion
		}
		for _, it := range env.Items {
			if items >= maxItems {
				return rv, false, Responded // item budget: truncated, not complete
			}
			if err := fn(it); err != nil {
				return rv, false, Unexpected
			}
			items++
		}
		if env.Metadata.Continue == "" {
			return rv, true, Responded
		}
		cont = env.Metadata.Continue
	}
	return rv, false, Responded // page budget exhausted → incomplete
}

func (c *WatchClient) getInto(ctx context.Context, path, query string, limit int64, into any) State {
	rctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	if err := c.limiter.Wait(rctx); err != nil {
		if rctx.Err() == nil {
			return Throttled
		}
		return transportState(rctx, err)
	}
	ep := c.endpoint
	ep.Path, ep.RawQuery = path, query
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, ep.String(), nil)
	if err != nil {
		return Unexpected
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return transportState(rctx, err)
	}
	defer resp.Body.Close()
	if st := responseState(resp.StatusCode); st != Responded {
		return st
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return transportState(rctx, err)
	}
	if int64(len(data)) > limit || json.Unmarshal(data, into) != nil {
		return Unexpected
	}
	return Responded
}

// Scrape reads one virt-handler Pod's Prometheus text metrics through the API
// server Pod proxy (GET only, policy-allowlisted path, byte- and line-capped) and
// passes each line to fn. Forbidden means the optional pods/proxy read is not
// granted.
func (c *WatchClient) Scrape(ctx context.Context, namespace, pod string, fn func(line []byte) error) State {
	path, ok := HandlerMetricsPath(namespace, pod)
	if !ok {
		return Forbidden
	}
	return c.scrape(ctx, path, fn)
}

// ScrapeExporter reads one GPU exporter Pod's metrics (DCGM or the HAMi
// monitor) through the Pod proxy, with the same caps as Scrape.
func (c *WatchClient) ScrapeExporter(ctx context.Context, e Exporter, namespace, pod string, fn func(line []byte) error) State {
	path, ok := ExporterPath(e, namespace, pod)
	if !ok {
		return Forbidden
	}
	return c.scrape(ctx, path, fn)
}

func (c *WatchClient) scrape(ctx context.Context, path string, fn func(line []byte) error) State {
	rctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	if err := c.limiter.Wait(rctx); err != nil {
		if rctx.Err() == nil {
			return Throttled
		}
		return transportState(rctx, err)
	}
	ep := c.endpoint
	ep.Path, ep.RawQuery = c.endpoint.Path+path, ""
	req, err := http.NewRequestWithContext(rctx, http.MethodGet, ep.String(), nil)
	if err != nil {
		return Unexpected
	}
	req.Header.Set("Accept", "text/plain")
	resp, err := c.http.Do(req)
	if err != nil {
		return transportState(rctx, err)
	}
	defer resp.Body.Close()
	if st := responseState(resp.StatusCode); st != Responded {
		return st
	}
	counted := &countingReader{r: resp.Body, limit: scrapeBytes}
	sc := bufio.NewScanner(counted)
	sc.Buffer(make([]byte, 0, 4096), scrapeLine)
	for sc.Scan() {
		if err := fn(sc.Bytes()); err != nil {
			return Unexpected
		}
	}
	if err := sc.Err(); err != nil {
		if rctx.Err() != nil {
			return transportState(rctx, err)
		}
		return Unexpected // over the byte or line budget, or a broken stream
	}
	return Responded
}

type watchFrame struct {
	Type   string          `json:"type"`
	Object json.RawMessage `json:"object"`
}

// Watch opens a bounded watch from resourceVersion and streams events to fn,
// advancing the returned resourceVersion from events and bookmarks. It returns:
// Responded on a clean/timeout close (resume from the returned rv); Expired on a
// 410 "too old resource version" (caller must relist); or a transport/HTTP State.
// The connection is byte-capped; an oversized single object is dropped.
func (c *WatchClient) Watch(ctx context.Context, d resource.Definition, namespace, rv string, timeoutSeconds int, fn func(eventType string, obj json.RawMessage) error) (string, State) {
	path, ok := c.collectionPath(d, namespace)
	if !ok {
		return rv, Forbidden
	}
	vals := url.Values{"watch": {"true"}, "allowWatchBookmarks": {"true"}, "timeoutSeconds": {strconv.Itoa(timeoutSeconds)}}
	if rv != "" {
		vals.Set("resourceVersion", rv)
	}
	ep := c.endpoint
	ep.Path, ep.RawQuery = path, vals.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ep.String(), nil)
	if err != nil {
		return rv, Unexpected
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return rv, transportState(ctx, err)
	}
	defer resp.Body.Close()
	if st := responseState(resp.StatusCode); st != Responded {
		return rv, st
	}
	dec := json.NewDecoder(&countingReader{r: resp.Body, limit: watchConnBytes})
	for {
		var frame watchFrame
		if err := dec.Decode(&frame); err != nil {
			if errors.Is(err, io.EOF) {
				return rv, Responded
			}
			return rv, transportState(ctx, err)
		}
		switch frame.Type {
		case "BOOKMARK":
			if v := objectRV(frame.Object); v != "" {
				rv = v
			}
		case "ERROR":
			if expiredStatus(frame.Object) {
				return rv, Expired
			}
			return rv, Unexpected
		case "ADDED", "MODIFIED", "DELETED":
			if len(frame.Object) > objectBytes {
				continue // over per-object budget: dropped, cluster facet is marked Partial by the caller
			}
			if err := fn(frame.Type, frame.Object); err != nil {
				return rv, Unexpected
			}
			if v := objectRV(frame.Object); v != "" {
				rv = v
			}
		}
	}
}

// countingReader caps the total bytes read from a stream; exceeding the cap ends
// the watch with an error so the caller reconnects (and relists).
type countingReader struct {
	r     io.Reader
	n     int64
	limit int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	if c.n >= c.limit {
		return 0, errors.New("watch stream exceeded byte budget")
	}
	if int64(len(p)) > c.limit-c.n {
		p = p[:c.limit-c.n]
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func objectRV(raw json.RawMessage) string {
	var m struct {
		Metadata struct {
			ResourceVersion string `json:"resourceVersion"`
		} `json:"metadata"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	return m.Metadata.ResourceVersion
}

func expiredStatus(raw json.RawMessage) bool {
	var s struct {
		Reason string `json:"reason"`
		Code   int    `json:"code"`
	}
	if json.Unmarshal(raw, &s) != nil {
		return false
	}
	return s.Reason == "Expired" || s.Code == http.StatusGone
}
