// Package app opens isolated read sessions for discovered contexts.
package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/openkubes/ok-fleet/internal/config"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

type App struct {
	input       fleet.Inputs
	slots       chan struct{}
	store       *config.Store
	required    bool
	preferShell bool
}

func New(input fleet.Inputs) *App {
	return &App{input: input, slots: make(chan struct{}, capacity)}
}

func NewWithConfig(input fleet.Inputs, store config.Store, required, preferShell bool) *App {
	a := New(input)
	a.store, a.required, a.preferShell = &store, required, preferShell
	return a
}

func (a *App) ConfigPath() string {
	if a.store == nil {
		return ""
	}
	return a.store.Path
}

type Catalog struct {
	registry    *fleet.Registry
	slots       chan struct{}
	targets     map[fleet.ID]chan struct{}
	custom      []resource.CustomKey
	settings    config.Config
	preferShell bool
}

func (a *App) Discover(ctx context.Context) (*Catalog, error) {
	input := a.input
	input.Targets = slices.Clone(a.input.Targets)
	var settings config.Config
	if a.store != nil {
		var err error
		settings, err = a.store.Load()
		if err != nil && (a.required || !errors.Is(err, os.ErrNotExist)) {
			if errors.Is(err, os.ErrNotExist) {
				return nil, errors.New("Fleet configuration file does not exist")
			}
			return nil, fmt.Errorf("Fleet configuration · %w", err)
		}
		for _, cluster := range settings.Clusters {
			path, err := a.store.Resolve(cluster.Kubeconfig)
			if err != nil {
				return nil, fmt.Errorf("Fleet configuration · cluster %s · %w", cluster.Name, err)
			}
			input.Targets = append(input.Targets, fleet.TargetRef{Name: cluster.Name, File: path, Context: cluster.Context, AutoConnect: cluster.AutoConnect})
		}
	}
	discovered, err := fleet.Scan(ctx, input)
	if err != nil {
		return nil, err
	}
	entries := discovered.Search("")
	targets := make(map[fleet.ID]chan struct{}, len(entries))
	for _, e := range entries {
		targets[e.ID] = make(chan struct{}, 1)
	}
	return &Catalog{registry: discovered, slots: a.slots, targets: targets, custom: a.input.Custom, settings: settings, preferShell: a.preferShell}, nil
}

func (c *Catalog) Search(query string) []fleet.Entry { return c.registry.Search(query) }
func (c *Catalog) Issues() []fleet.Issue             { return c.registry.Issues() }

func (c *Catalog) Active() (fleet.Entry, string) {
	if c.preferShell || len(c.settings.Clusters) == 0 {
		return c.registry.Active()
	}
	targets := c.ConfiguredTargets()
	if c.settings.Active == "" {
		for _, t := range targets {
			if t.AutoConnect && t.Problem == "" {
				return t.Entry, ""
			}
		}
		return fleet.Entry{}, "No active fleet target selected. Choose a target with Enter."
	}
	for _, t := range targets {
		if t.Name == c.settings.Active {
			if t.Entry.ID.Source == "" {
				return fleet.Entry{}, "Configured active cluster " + t.Name + " is unavailable."
			}
			return t.Entry, ""
		}
	}
	return fleet.Entry{}, "Configured active cluster could not be resolved."
}

func (c *Catalog) ConfiguredTargets() []fleet.ConfiguredTarget { return c.registry.ConfiguredTargets() }

func (c *Catalog) ConfiguredDefault() string { return c.settings.Active }

type Session struct {
	entry    fleet.Entry
	catalog  *Catalog
	client   *kube.Client
	lifetime context.Context
	cancel   context.CancelFunc
}

// OpenSession validates the selected source revision and prepares an isolated
// client without dialing its endpoint.
func (c *Catalog) OpenSession(ctx context.Context, e fleet.Entry) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, ok := c.targets[e.ID]; !ok || e.Blocked != "" {
		return nil, fleet.ErrBlocked
	}
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	m, err := c.registry.OpenMaterial(e)
	if err != nil {
		return nil, err
	}
	client, err := kube.New(m, c.custom...)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		client.Close()
		return nil, err
	}
	lifetime, cancel := context.WithCancel(context.Background())
	return &Session{entry: e, catalog: c, client: client, lifetime: lifetime, cancel: cancel}, nil
}

func (s *Session) Identity() fleet.ID { return s.entry.ID }

// Entry returns the fleet entry backing this session.
func (s *Session) Entry() fleet.Entry { return s.entry }

// Material reconstructs the read-only credentials for this session's source
// revision, for the bounded live-topology watcher. It dials no endpoint; it only
// rebuilds the same material OpenSession uses, through the unchanged ADR-001
// credential path (no exec-auth expansion).
func (s *Session) Material() (fleet.Material, error) {
	return s.catalog.registry.OpenMaterial(s.entry)
}

func (s *Session) Close() {
	s.cancel()
	s.client.Close()
}

// Probe checks the source revision after waiting for capacity and before any
// request. A changed source invalidates the session even when the name matches.
func (s *Session) Probe(ctx context.Context) (kube.Result, error) {
	var result kube.Result
	err := s.read(ctx, func(ctx context.Context) { result = s.client.Probe(ctx) })
	return result, err
}

// Summary uses the same source revision, lifecycle and request budget as Probe.
func (s *Session) Summary(ctx context.Context) (kube.Summary, error) {
	var result kube.Summary
	err := s.read(ctx, func(ctx context.Context) { result = s.client.Summary(ctx) })
	return result, err
}

func (s *Session) read(ctx context.Context, run func(context.Context)) error {
	if err := s.lifetime.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.lifetime, cancel)
	defer stop()
	target := s.catalog.targets[s.entry.ID]
	select {
	case target <- struct{}{}:
		defer func() { <-target }()
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case s.catalog.slots <- struct{}{}:
		defer func() { <-s.catalog.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.catalog.registry.Validate(s.entry); err != nil {
		s.Close()
		return err
	}
	run(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.catalog.registry.Validate(s.entry); err != nil {
		s.Close()
		return err
	}
	return nil
}

func (s *Session) Inventory(ctx context.Context, collection resource.Collection, scope resource.Scope) (kube.Inventory, error) {
	var result kube.Inventory
	err := s.read(ctx, func(ctx context.Context) { result = s.client.Inventory(ctx, collection, scope) })
	return result, err
}

func (s *Session) Object(ctx context.Context, collection resource.Collection, key resource.Key) (kube.Details, error) {
	var result kube.Details
	err := s.read(ctx, func(ctx context.Context) { result = s.client.Object(ctx, collection, key) })
	return result, err
}

func (s *Session) FleetSummary(ctx context.Context) (kube.Summary, error) {
	var result kube.Summary
	err := s.read(ctx, func(ctx context.Context) { result = s.client.FleetSummary(ctx) })
	return result, err
}

func (s *Session) InventoryWithMetrics(ctx context.Context, collection resource.Collection, scope resource.Scope) (kube.Inventory, error) {
	var result kube.Inventory
	err := s.read(ctx, func(ctx context.Context) { result = s.client.InventoryWithMetrics(ctx, collection, scope) })
	return result, err
}

func (s *Session) ObjectWithMetrics(ctx context.Context, collection resource.Collection, key resource.Key) (kube.Details, error) {
	var result kube.Details
	err := s.read(ctx, func(ctx context.Context) { result = s.client.ObjectWithMetrics(ctx, collection, key) })
	return result, err
}
