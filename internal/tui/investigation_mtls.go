package tui

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

func newNativeInvestigationHTTPS(profile nativeDiagnosticsProfile, roots *x509.CertPool, identity investigationIdentity) (*investigationHTTPS, error) {
	client, err := newInvestigationHTTPS(profile.Origin, roots, identity)
	if err != nil {
		return nil, err
	}
	switch {
	case profile.Origin == nativeSharedOrigin && profile.Issuer == nativeSharedIssuer:
		certPEM, err := readDeviceCredential(profile.ClientCertFile)
		if err != nil {
			return nil, err
		}
		keyPEM, err := readDeviceCredential(profile.ClientKeyFile)
		if err != nil {
			return nil, err
		}
		defer clear(keyPEM)
		pair, err := tls.X509KeyPair(certPEM, keyPEM)
		now := time.Now()
		if err != nil || pair.Leaf == nil || pair.Leaf.IsCA ||
			!slices.Contains(pair.Leaf.ExtKeyUsage, x509.ExtKeyUsageClientAuth) ||
			now.Before(pair.Leaf.NotBefore) || !now.Before(pair.Leaf.NotAfter) {
			return nil, errors.New("The Shared diagnostics device certificate or key is invalid or expired.")
		}
		// Configure only the route transport, before sign-in or its first request.
		// The separate OIDC and regular Kubernetes transports never receive the key.
		client.client.Transport.(*http.Transport).TLSClientConfig.Certificates = []tls.Certificate{pair}
	case profile.Origin == nativeKindOrigin && profile.Issuer == nativeKindIssuer &&
		profile.ClientCertFile == "" && profile.ClientKeyFile == "":
	default:
		return nil, errors.New("The native diagnostics route and issuer are not an approved pair.")
	}
	return client, nil
}

func readDeviceCredential(path string) ([]byte, error) {
	const limit = 64 << 10
	invalid := errors.New("The Shared diagnostics credential file is unavailable or not owner-private.")
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, invalid
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG ||
		stat.Mode&0o077 != 0 || stat.Uid != uint32(os.Geteuid()) || stat.Size > limit {
		return nil, invalid
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) > limit {
		clear(data)
		return nil, invalid
	}
	return data, nil
}
