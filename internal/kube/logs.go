package kube

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

const MaxLogTail = 10000
const maxLogLine = 4096

type LogOptions struct {
	Container                    string
	Tail                         int
	Follow, Previous, Timestamps bool
}

func (o LogOptions) valid() bool {
	return len(validation.IsDNS1123Label(o.Container)) == 0 && o.Tail >= 1 && o.Tail <= MaxLogTail &&
		(!o.Previous || !o.Follow)
}

func (o LogOptions) query() string {
	return url.Values{
		"container": {o.Container}, "tailLines": {strconv.Itoa(o.Tail)},
		"follow": {strconv.FormatBool(o.Follow)}, "previous": {strconv.FormatBool(o.Previous)},
		"timestamps": {strconv.FormatBool(o.Timestamps)},
	}.Encode()
}

func (g readPolicy) logRoute(path, raw string) bool {
	rest, found := strings.CutPrefix(path, g.origin.Path+"/api/v1/namespaces/")
	parts := strings.Split(rest, "/")
	if !found || len(parts) != 4 || parts[1] != "pods" || parts[3] != "log" ||
		len(validation.IsDNS1123Label(parts[0])) != 0 || len(validation.IsDNS1123Subdomain(parts[2])) != 0 || len(raw) > 256 {
		return false
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return false
	}
	tail, _ := strconv.Atoi(q.Get("tailLines"))
	o := LogOptions{Container: q.Get("container"), Tail: tail, Follow: q.Get("follow") == "true",
		Previous: q.Get("previous") == "true", Timestamps: q.Get("timestamps") == "true"}
	return o.valid() && o.query() == raw
}

// StreamLogs uses a separate transport with a bounded handshake and a caller
// owned stream lifetime, so a follow never occupies an inventory connection.
func StreamLogs(ctx context.Context, material fleet.Material, key resource.Key, options LogOptions, emit func(string) bool) error {
	endpoint, config, err := targetConfig(material)
	if err != nil {
		return err
	}
	origin := *endpoint
	endpoint.Path += "/api/v1/namespaces/" + key.Namespace + "/pods/" + key.Name + "/log"
	endpoint.RawQuery = options.query()
	if !options.valid() || len(validation.IsDNS1123Label(key.Namespace)) != 0 ||
		len(validation.IsDNS1123Subdomain(key.Name)) != 0 || key.UID == "" {
		return errors.New("invalid log target or options")
	}
	transport, auth, err := targetTransport(config)
	if err != nil {
		return err
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: readPolicy{origin: origin, logsOnly: true, next: auth}, CheckRedirect: rejectRedirect}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return errors.New("invalid log request")
	}
	// The API server negotiates a Kubernetes media type before it streams the
	// plain-text log body. Use the same Accept value as the default client-go request.
	req.Header.Set("Accept", "application/json, */*")
	resp, err := client.Do(req)
	if err != nil {
		return errors.New(string(transportState(ctx, err)))
	}
	defer resp.Body.Close()
	if state := responseState(resp.StatusCode); state != Responded {
		return fmt.Errorf("Pod logs: %s (HTTP %d)", state, resp.StatusCode)
	}
	reader := bufio.NewReaderSize(resp.Body, maxLogLine)
	for {
		line, more, err := reader.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return errors.New(string(transportState(ctx, err)))
		}
		text := string(line)
		if more {
			text += " … [line truncated]"
		}
		if !emit(text) {
			return ctx.Err()
		}
		for more {
			_, more, err = reader.ReadLine()
			if err != nil {
				if errors.Is(err, io.EOF) {
					return nil
				}
				return errors.New(string(transportState(ctx, err)))
			}
		}
	}
}
