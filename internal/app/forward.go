package app

import (
	"context"
	"time"

	"github.com/openkubes/ok-fleet/internal/forwarding"
	"github.com/openkubes/ok-fleet/internal/kube"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func (s *Session) ForwardOptions(ctx context.Context, kind resource.Kind, key resource.Key) (kube.ForwardOptions, error) {
	var result kube.ForwardOptions
	var probeErr error
	err := s.read(ctx, func(ctx context.Context) { result, probeErr = s.client.ForwardOptions(ctx, kind, key) })
	if err != nil {
		return result, err
	}
	return result, probeErr
}

func (s *Session) StartForward(ctx context.Context, manager *forwarding.Manager, kind resource.Kind, key resource.Key, choice kube.ForwardChoice, local uint16) (uint64, error) {
	return manager.Start(ctx, forwarding.Target{
		ID: s.entry.ID, Cluster: s.entry.DisplayName(), Kind: kind, Resource: key, Pod: choice.Pod,
		PortName: choice.Name, Local: local, Remote: choice.Port,
	}, func(ctx context.Context, ready func(uint16)) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		stop := context.AfterFunc(s.lifetime, cancel)
		defer stop()
		var probeErr error
		check, finishCheck := context.WithTimeout(ctx, 10*time.Second)
		err := s.read(check, func(ctx context.Context) { probeErr = s.client.ConfirmForward(ctx, kind, key, choice) })
		finishCheck()
		if err != nil {
			return err
		}
		if probeErr != nil {
			return probeErr
		}
		material, err := s.catalog.registry.OpenMaterial(s.entry)
		if err != nil {
			return err
		}
		done := make(chan error, 1)
		go func() { done <- forwarding.Run(ctx, material, choice.Pod, local, choice.Port, ready) }()
		identity := time.NewTicker(2 * time.Second)
		defer identity.Stop()
		probe := time.NewTicker(15 * time.Second)
		defer probe.Stop()
		for {
			select {
			case err := <-done:
				return err
			case <-ctx.Done():
				<-done
				return ctx.Err()
			case <-identity.C:
				if err := s.catalog.registry.Validate(s.entry); err != nil {
					cancel()
					<-done
					return err
				}
			case <-probe.C:
				check, finishCheck := context.WithTimeout(ctx, 8*time.Second)
				err := s.read(check, func(ctx context.Context) { probeErr = s.client.CheckForwardPod(ctx, choice.Pod) })
				finishCheck()
				if err == nil {
					err = probeErr
				}
				if err != nil {
					cancel()
					<-done
					return err
				}
			}
		}
	})
}
