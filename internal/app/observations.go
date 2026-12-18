package app

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func (s *Session) Events(ctx context.Context, namespace, uid string) (kube.Events, error) {
	var result kube.Events
	err := s.read(ctx, func(ctx context.Context) { result = s.client.Events(ctx, namespace, uid) })
	return result, err
}

func (s *Session) Logs(ctx context.Context, key resource.Key, options kube.LogOptions, emit func(string) bool) error {
	pod, err := s.Object(ctx, resource.Collection{Kind: resource.Pods}, key)
	if err != nil {
		return err
	}
	if pod.State != kube.Responded {
		return errors.New(string(pod.State))
	}
	if !slices.ContainsFunc(pod.Object.Containers, func(c resource.Container) bool { return c.Name == options.Container }) {
		return errors.New("container is no longer present on this Pod")
	}
	material, err := s.catalog.registry.OpenMaterial(s.entry)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	stop := context.AfterFunc(s.lifetime, cancel)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- kube.StreamLogs(ctx, material, key, options, emit) }()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			return err
		case <-ctx.Done():
			<-done
			return ctx.Err()
		case <-ticker.C:
			if err := s.catalog.registry.Validate(s.entry); err != nil {
				cancel()
				<-done
				return err
			}
		}
	}
}
