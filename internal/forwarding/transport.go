// Package forwarding owns the explicitly initiated Pod streaming capability.
package forwarding

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/go-logr/logr"
	"github.com/gorilla/websocket"
	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
	"k8s.io/apimachinery/pkg/util/portforward"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/rest"
	loopback "k8s.io/client-go/tools/portforward"
	"k8s.io/klog/v2"
)

const bindAddress = "127.0.0.1"
const handshakeTimeout = 5 * time.Second

type podDialer struct {
	ctx      context.Context
	endpoint url.URL
	tls      *tls.Config
	token    string
}

func newPodDialer(ctx context.Context, m fleet.Material, pod resource.Key) (podDialer, error) {
	endpoint, err := url.Parse(m.Server)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil ||
		endpoint.Opaque != "" || endpoint.RawPath != "" || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" ||
		pod.UID == "" || len(validation.IsDNS1123Label(pod.Namespace)) != 0 || len(validation.IsDNS1123Subdomain(pod.Name)) != 0 {
		return podDialer{}, errors.New("invalid HTTPS forwarding target")
	}
	cfg := &rest.Config{Host: m.Server, TLSClientConfig: rest.TLSClientConfig{
		CAData: m.CA, CertData: m.Certificate, KeyData: m.Key, ServerName: m.TLSServerName,
	}}
	tlsConfig, err := rest.TLSConfigFor(cfg)
	if err != nil {
		return podDialer{}, errors.New("invalid forwarding TLS credentials")
	}
	if tlsConfig == nil {
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	endpoint.Path += "/api/v1/namespaces/" + pod.Namespace + "/pods/" + pod.Name + "/portforward"
	endpoint.Scheme = "wss"
	return podDialer{ctx: ctx, endpoint: *endpoint, tls: tlsConfig, token: m.Token}, nil
}

func (d podDialer) Dial(protocols ...string) (httpstream.Connection, string, error) {
	if len(protocols) != 1 || protocols[0] != loopback.PortForwardProtocolV1Name {
		return nil, "", errors.New("unsupported forwarding protocol")
	}
	ctx, cancel := context.WithTimeout(d.ctx, handshakeTimeout)
	defer cancel()
	var stopHandshake func() bool
	tcp := &net.Dialer{Timeout: handshakeTimeout}
	dialer := websocket.Dialer{
		NetDialContext: func(dialCtx context.Context, network, address string) (net.Conn, error) {
			conn, err := tcp.DialContext(dialCtx, network, address)
			if err == nil {
				stopHandshake = context.AfterFunc(ctx, func() { conn.Close() })
			}
			return conn, err
		},
		TLSClientConfig:  d.tls,
		HandshakeTimeout: handshakeTimeout,
		Subprotocols:     []string{portforward.WebsocketsSPDYTunnelingPrefix + protocols[0]},
	}

	headers := make(http.Header)
	if d.token != "" {
		headers.Set("Authorization", "Bearer "+d.token)
	}
	// The WebSocket dialer performs one handshake at this exact URL and does
	// not follow redirects. No proxy or general-purpose request surface exists.
	conn, resp, err := dialer.DialContext(ctx, d.endpoint.String(), headers)
	if stopHandshake != nil {
		stopHandshake()
	}
	if err != nil {
		if resp != nil {
			defer resp.Body.Close()
			switch {
			case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
				return nil, "", errors.New("Kubernetes denied Pod port forwarding")
			case resp.StatusCode >= 300 && resp.StatusCode < 400:
				return nil, "", errors.New("port forwarding redirect rejected")
			default:
				return nil, "", fmt.Errorf("Kubernetes WebSocket upgrade failed (HTTP %d)", resp.StatusCode)
			}
		}
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		var verification *tls.CertificateVerificationError
		if errors.As(err, &verification) {
			return nil, "", errors.New("forwarding TLS peer verification failed")
		}
		return nil, "", errors.New("could not connect to the forwarding endpoint")
	}
	if conn.Subprotocol() != dialer.Subprotocols[0] {
		conn.Close()
		return nil, "", errors.New("Kubernetes did not negotiate the forwarding protocol")
	}
	conn.SetReadLimit(1 << 20)
	tunnel := loopback.NewTunnelingConnectionWithLogger(logr.Discard(), conn)
	stream, err := spdy.NewClientConnectionWithPings(tunnel, loopback.PingPeriod)
	if err != nil {
		tunnel.Close()
		return nil, "", errors.New("could not initialize the forwarding stream")
	}
	return boundedConnection{Connection: stream}, protocols[0], nil
}

type boundedConnection struct {
	httpstream.Connection
}

type boundedErrorStream struct {
	httpstream.Stream
	reader io.Reader
}

func (s boundedErrorStream) Read(p []byte) (int, error) { return s.reader.Read(p) }

func (c boundedConnection) CreateStream(headers http.Header) (httpstream.Stream, error) {
	stream, err := c.Connection.CreateStream(headers)
	if err != nil || headers.Get(corev1.StreamType) != corev1.StreamTypeError {
		return stream, err
	}
	return boundedErrorStream{Stream: stream, reader: io.LimitReader(stream, 4096)}, nil
}

func (c boundedConnection) RemoveStreams(streams ...httpstream.Stream) {
	for i, stream := range streams {
		if bounded, ok := stream.(boundedErrorStream); ok {
			streams[i] = bounded.Stream
		}
	}
	c.Connection.RemoveStreams(streams...)
}

// Run blocks until the upgraded connection or its owning session closes.
func Run(ctx context.Context, m fleet.Material, pod resource.Key, local, remote uint16, bound func(uint16)) error {
	dialer, err := newPodDialer(ctx, m, pod)
	if err != nil {
		return err
	}
	ready := make(chan struct{})
	f, err := loopback.NewOnAddressesWithContext(klog.NewContext(ctx, logr.Discard()), dialer, []string{bindAddress},
		[]string{fmt.Sprintf("%d:%d", local, remote)}, ready, io.Discard, io.Discard)
	if err != nil {
		return errors.New("invalid forwarding ports")
	}
	done := make(chan error, 1)
	go func() { done <- f.ForwardPorts() }()
	select {
	case <-ready:
		ports, err := f.GetPorts()
		if err == nil && len(ports) == 1 {
			bound(ports[0].Local)
		}
		return <-done
	case err := <-done:
		return err
	}
}
