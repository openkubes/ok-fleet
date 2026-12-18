package kube

import (
	"context"
	"errors"
	"slices"

	"github.com/openkubes/ok-fleet/internal/resource"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
)

type ForwardChoice struct {
	Pod               resource.Key
	Port, ServicePort uint16
	Name              string
}

type ForwardOptions struct {
	Choices   []ForwardChoice
	Truncated bool
}

func (c *Client) rawPod(ctx context.Context, key resource.Key) (corev1.Pod, error) {
	return verifiedForwardObject[corev1.Pod](ctx, c, resource.Pods, key, func(p corev1.Pod) resource.Object {
		return object(p.ObjectMeta, string(p.Status.Phase))
	})
}

func (c *Client) rawService(ctx context.Context, key resource.Key) (corev1.Service, error) {
	return verifiedForwardObject(ctx, c, resource.Services, key, serviceObject)
}

func verifiedForwardObject[T any](ctx context.Context, c *Client, kind resource.Kind, key resource.Key, project func(T) resource.Object) (T, error) {
	var raw detailPayload[T]
	d, path, ok := c.inventoryPath(resource.Collection{Kind: kind}, key.Namespace, key.Name)
	if !ok || key.UID == "" || key.Name == "" {
		return raw.object, errors.New("invalid forwarding resource identity")
	}
	state := c.get(ctx, path, "", maxPageBytes, &raw)
	if state != Responded {
		return raw.object, errors.New(string(state))
	}
	if raw.meta.Kind != d.ItemKind || raw.meta.APIVersion != d.GroupVersion || project(raw.object).Key != key {
		return raw.object, errors.New(string(Replaced))
	}
	return raw.object, nil
}

func (c *Client) ForwardOptions(ctx context.Context, kind resource.Kind, key resource.Key) (ForwardOptions, error) {
	switch kind {
	case resource.Pods:
		pod, err := c.rawPod(ctx, key)
		if err != nil {
			return ForwardOptions{}, err
		}
		if !running(pod) {
			return ForwardOptions{}, errors.New("select a running Pod")
		}
		return ForwardOptions{Choices: podPorts(pod)}, nil
	case resource.Services:
		service, err := c.rawService(ctx, key)
		if err != nil {
			return ForwardOptions{}, err
		}
		if service.Spec.Type == corev1.ServiceTypeExternalName || len(service.Spec.Selector) == 0 {
			return ForwardOptions{}, errors.New("Services need a Pod selector and a TCP port")
		}
		d, route, ok := c.inventoryPath(resource.Collection{Kind: resource.Pods}, key.Namespace, "")
		if !ok {
			return ForwardOptions{}, errors.New("invalid Pod namespace")
		}
		ctx, cancel := context.WithTimeout(ctx, summaryTimeout)
		defer cancel()
		const optionLimit = 200
		var result ForwardOptions
		selector := labels.SelectorFromSet(service.Spec.Selector)
		list := inventory(c.inventoryPages(ctx, route, ""), d, resource.Scope{Namespace: key.Namespace}, func(p corev1.Pod) resource.Object {
			o := object(p.ObjectMeta, "")
			if running(p) && selector.Matches(labels.Set(p.Labels)) {
				remaining := optionLimit - len(result.Choices)
				if remaining == 0 {
					result.Truncated = true
				} else {
					choices := servicePorts(service, p)
					result.Truncated = result.Truncated || len(choices) > remaining
					result.Choices = append(result.Choices, choices[:min(len(choices), remaining)]...)
				}
			}
			return o
		})
		if list.State != Responded {
			return ForwardOptions{}, errors.New(string(list.State))
		}
		result.Truncated = result.Truncated || list.Truncated
		if len(result.Choices) == 0 {
			return result, errors.New("no compatible TCP mapping in the observed running Pods")
		}
		return result, nil
	default:
		return ForwardOptions{}, errors.New("select a Pod or Service")
	}
}

func (c *Client) ConfirmForward(ctx context.Context, kind resource.Kind, key resource.Key, choice ForwardChoice) error {
	if choice.Port == 0 || choice.Pod.Namespace != key.Namespace {
		return errors.New("invalid forwarding choice")
	}
	pod, err := c.rawPod(ctx, choice.Pod)
	if err != nil {
		return err
	}
	if !running(pod) {
		return errors.New("the selected Pod is no longer running")
	}
	switch kind {
	case resource.Pods:
		if key == choice.Pod && choice.ServicePort == 0 {
			return nil
		}
	case resource.Services:
		service, err := c.rawService(ctx, key)
		if err != nil {
			return err
		}
		if service.Spec.Type != corev1.ServiceTypeExternalName && len(service.Spec.Selector) > 0 &&
			labels.SelectorFromSet(service.Spec.Selector).Matches(labels.Set(pod.Labels)) && slices.Contains(servicePorts(service, pod), choice) {
			return nil
		}
	}
	return errors.New("the selected forwarding target changed")
}

func (c *Client) CheckForwardPod(ctx context.Context, key resource.Key) error {
	pod, err := c.rawPod(ctx, key)
	if err != nil {
		return err
	}
	if !running(pod) {
		return errors.New("the selected Pod is no longer running")
	}
	return nil
}

func running(p corev1.Pod) bool {
	return p.Status.Phase == corev1.PodRunning && p.DeletionTimestamp == nil
}

func tcp(protocol corev1.Protocol, port int32) bool {
	return (protocol == "" || protocol == corev1.ProtocolTCP) && port > 0 && port <= 65535
}

func podPorts(p corev1.Pod) []ForwardChoice {
	key := object(p.ObjectMeta, "").Key
	var result []ForwardChoice
	seen := make(map[ForwardChoice]bool)
	containers := slices.Clone(p.Spec.Containers)
	for _, init := range p.Spec.InitContainers {
		if init.RestartPolicy != nil && *init.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			containers = append(containers, init)
		}
	}
	for _, c := range containers {
		for _, port := range c.Ports {
			if tcp(port.Protocol, port.ContainerPort) {
				choice := ForwardChoice{Pod: key, Port: uint16(port.ContainerPort), Name: port.Name}
				if !seen[choice] {
					seen[choice] = true
					result = append(result, choice)
				}
			}
		}
	}
	return result
}

func servicePorts(s corev1.Service, p corev1.Pod) []ForwardChoice {
	key := object(p.ObjectMeta, "").Key
	named := make(map[string]uint16)
	for _, port := range podPorts(p) {
		if previous, found := named[port.Name]; found && previous != port.Port {
			named[port.Name] = 0
		} else {
			named[port.Name] = port.Port
		}
	}
	var result []ForwardChoice
	for _, port := range s.Spec.Ports {
		if !tcp(port.Protocol, port.Port) {
			continue
		}
		target := port.TargetPort.IntVal
		if port.TargetPort.Type == intstr.String {
			matched := named[port.TargetPort.StrVal]
			if matched == 0 {
				continue
			}
			target = int32(matched)
		} else if target == 0 {
			target = port.Port
		}
		if tcp(port.Protocol, target) {
			result = append(result, ForwardChoice{Pod: key, Port: uint16(target), ServicePort: uint16(port.Port), Name: port.Name})
		}
	}
	return result
}
