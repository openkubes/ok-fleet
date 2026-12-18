// Package config stores the fleet's local kubeconfig references.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v2"
)

const (
	Version     = 1
	maxBytes    = 64 << 10
	maxClusters = 256
)

var clusterName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)

type Cluster struct {
	Name        string `yaml:"name"`
	Kubeconfig  string `yaml:"kubeconfig"`
	Context     string `yaml:"context,omitempty"`
	AutoConnect bool   `yaml:"autoConnect,omitempty"`
}

type Config struct {
	Version  int       `yaml:"version"`
	Active   string    `yaml:"active,omitempty"`
	Clusters []Cluster `yaml:"clusters"`
}

func Decode(raw []byte) (Config, error) {
	var c Config
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.SetStrict(true)
	if len(raw) > maxBytes || decoder.Decode(&c) != nil {
		return Config{}, errors.New("invalid fleet YAML. Use version, active and clusters with name, kubeconfig, optional context and autoConnect")
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return Config{}, errors.New("fleet configuration must contain one YAML document")
	}
	if err := c.Validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

func (c Config) Validate() error {
	if c.Version != Version {
		return fmt.Errorf("fleet configuration requires version %d", Version)
	}
	if len(c.Clusters) > maxClusters {
		return fmt.Errorf("fleet configuration supports up to %d cluster references", maxClusters)
	}
	seen := make(map[string]bool, len(c.Clusters))
	for i, entry := range c.Clusters {
		if !clusterName.MatchString(entry.Name) {
			return fmt.Errorf("cluster %d has an invalid name", i+1)
		}
		if seen[entry.Name] {
			return fmt.Errorf("cluster name %q is repeated", entry.Name)
		}
		seen[entry.Name] = true
		if invalidPath(entry.Kubeconfig) {
			return fmt.Errorf("cluster %q needs a local kubeconfig path", entry.Name)
		}
		if len(entry.Context) > 1024 || invalidText(entry.Context) {
			return fmt.Errorf("cluster %q has an invalid context name", entry.Name)
		}
	}
	if c.Active != "" && !seen[c.Active] {
		return errors.New("active must name a configured cluster")
	}
	return nil
}

func invalidPath(path string) bool {
	return strings.TrimSpace(path) == "" || invalidText(path) || strings.Contains(path, "://") ||
		strings.HasPrefix(path, "~") && !strings.HasPrefix(path, "~/")
}

func invalidText(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

// Resolve expands ~/ and resolves relative references against the config directory.
func (s Store) Resolve(path string) (string, error) {
	if invalidPath(path) {
		return "", errors.New("expected a local kubeconfig path")
	}
	if relative, ok := strings.CutPrefix(path, "~/"); ok {
		if s.Home == "" {
			return "", errors.New("home directory is unavailable")
		}
		return filepath.Join(s.Home, relative), nil
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	return filepath.Join(filepath.Dir(s.Path), path), nil
}
