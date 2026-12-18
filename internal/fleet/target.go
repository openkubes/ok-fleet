package fleet

import (
	"errors"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"

	api "k8s.io/client-go/tools/clientcmd/api"
)

var (
	ErrChanged = errors.New("Kubeconfig changed or disappeared. Rescan the sources and select the context again.")
	ErrBlocked = errors.New("This context cannot connect with the current configuration.")
	ErrFiles   = errors.New("A credential or CA file is unreadable, outside its approved location, or too large.")
	ErrToken   = errors.New("The bearer token is empty or invalid.")
)

// Material contains credentials for one selected target. Keep it out of UI
// models, diagnostics, and storage.
type Material struct {
	Server, TLSServerName, Namespace string
	CA, Certificate, Key             []byte
	Token                            string
}

// targetURL accepts an HTTPS origin and an optional unambiguous API prefix.
func targetURL(server string) (*url.URL, error) {
	u, err := url.Parse(server)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil ||
		u.Hostname() == "" || u.ForceQuery || u.RawQuery != "" ||
		u.Fragment != "" || strings.ContainsAny(server, "#\\%") {
		return nil, ErrBlocked
	}
	host := u.Hostname()
	if !validHost(host) {
		return nil, ErrBlocked
	}
	if port := u.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return nil, ErrBlocked
		}
	} else if u.Host != host && u.Host != "["+host+"]" {
		return nil, ErrBlocked
	}
	prefix := strings.TrimSuffix(u.Path, "/")
	if prefix != "" && path.Clean(prefix) != prefix {
		return nil, ErrBlocked
	}
	for _, c := range prefix {
		if !asciiName(c) && c != '/' && c != '~' {
			return nil, ErrBlocked
		}
	}
	u.Path = prefix
	return u, nil
}

func asciiName(c rune) bool {
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' ||
		c == '.' || c == '-' || c == '_'
}

func validHost(host string) bool {
	if net.ParseIP(host) != nil {
		return true
	}
	if host == "" {
		return false
	}
	for _, c := range host {
		if !asciiName(c) {
			return false
		}
	}
	return true
}

func credentials(a *api.AuthInfo) (kind string, reason string) {
	if a == nil {
		return "None", "The context has no local user stanza."
	}
	switch {
	case a.Exec != nil:
		return "Exec auth", "Credential plugins are unavailable in Run 1."
	case a.AuthProvider != nil:
		return "Auth provider", "Legacy auth providers are unavailable in Run 1."
	case a.Impersonate != "" || a.ImpersonateUID != "" || len(a.ImpersonateGroups) != 0 || len(a.ImpersonateUserExtra) != 0:
		return "Impersonation", "Impersonation is unavailable."
	case a.Username != "" || a.Password != "":
		return "Basic auth", "Username and password authentication is unavailable."
	}
	token := a.Token != "" || a.TokenFile != ""
	cert := len(a.ClientCertificateData) != 0 || a.ClientCertificate != ""
	key := len(a.ClientKeyData) != 0 || a.ClientKey != ""
	switch {
	case token && (cert || key):
		return "Mixed auth", "Choose either a token or a client certificate."
	case token:
		return "Static token", ""
	case cert && key:
		return "Client certificate", ""
	case cert || key:
		return "Client certificate", "Both the client certificate and key are required."
	default:
		return "None", "A static token or client certificate is required."
	}
}
