package fleet

import (
	"net/url"
	"path/filepath"
	"strings"
)

// DisplayName is a presentation label. Client selection always uses ID.
func (e Entry) DisplayName() string {
	if e.FleetName != "" {
		return e.FleetName
	}
	for _, alias := range e.Aliases {
		if strings.TrimSpace(alias) != "" {
			return alias
		}
	}
	file := filepath.Base(e.ID.Source)
	stem := strings.TrimSuffix(file, filepath.Ext(file))
	for _, name := range []string{e.Cluster, e.ID.Context, stem} {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "", ".", "default", "kubernetes", "cluster", "context", "config", "kubeconfig":
			continue
		default:
			return name
		}
	}
	if endpoint, err := url.Parse(e.Server); err == nil && endpoint.Host != "" {
		return endpoint.Host
	}
	return e.ID.Context
}
