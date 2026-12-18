package kube

import (
	"context"
	"slices"
	"strings"

	"github.com/openkubes/ok-fleet/internal/resource"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	quantityapi "k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
	podresources "k8s.io/component-helpers/resource"
)

var endpointSlices = resource.Definition{
	GroupVersion: "discovery.k8s.io/v1", Plural: "endpointslices", ListKind: "EndpointSliceList",
	ItemKind: "EndpointSlice", Namespaced: true,
}

func (c *Client) addServiceEndpoints(ctx context.Context, objects []resource.Object, namespace string) {
	type serviceKey struct{ namespace, name string }
	targets := make(map[serviceKey]resource.Object)
	for _, o := range objects {
		if o.Field("Type") != string(corev1.ServiceTypeExternalName) {
			targets[serviceKey{o.Namespace, o.Name}] = o
		}
	}
	if len(targets) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, summaryTimeout)
	defer cancel()
	path := c.endpoint.Path + definitionRoot(endpointSlices)
	if namespace != "" {
		path += "/namespaces/" + namespace
	}
	path += "/" + endpointSlices.Plural
	endpoints := make(map[serviceKey]map[string]bool)
	slicesSeen := make(map[string]bool)
	ev := listEvidence(ctx, c, path, endpointSlices.ListKind, endpointSlices.GroupVersion, func(s discoveryv1.EndpointSlice) (string, signal) {
		uid := string(s.UID)
		if uid == "" || slicesSeen[uid] || len(validation.IsDNS1123Label(s.Namespace)) != 0 ||
			namespace != "" && namespace != s.Namespace {
			return uid, unknown
		}
		slicesSeen[uid] = true
		key := serviceKey{s.Namespace, s.Labels[discoveryv1.LabelServiceName]}
		service, match := targets[key]
		if !match {
			return uid, good
		}
		for _, owner := range s.OwnerReferences {
			if owner.Kind == "Service" && string(owner.UID) != service.UID {
				return uid, unknown
			}
		}
		seen := endpoints[key]
		if seen == nil {
			seen = make(map[string]bool)
			endpoints[key] = seen
		}
		state := good
		for _, ep := range s.Endpoints {
			id := ""
			if ep.TargetRef != nil && ep.TargetRef.UID != "" {
				id = "uid:" + string(ep.TargetRef.UID)
			} else if len(ep.Addresses) != 0 {
				addresses := slices.Clone(ep.Addresses)
				slices.Sort(addresses)
				id = "addr:" + strings.Join(addresses, ",")
			}
			if id == "" {
				state = unknown
				continue
			}
			seen[id] = seen[id] || ep.Conditions.Ready == nil || *ep.Conditions.Ready
		}
		return uid, state
	})
	coverage := resource.ReadCoverage{State: string(ev.Read), Available: ev.Read == Responded, Partial: ev.Truncated || ev.Unknown != 0 || ev.Read != Responded && ev.Total != 0}
	for i, o := range objects {
		if o.Field("Type") == string(corev1.ServiceTypeExternalName) {
			continue
		}
		values := endpoints[serviceKey{o.Namespace, o.Name}]
		summary := resource.Endpoints{ReadCoverage: coverage, Total: len(values)}
		for _, ready := range values {
			if ready {
				summary.Ready++
			}
		}
		objects[i].Endpoints = summary
	}
}

type workloadTotal struct {
	count  int
	budget corev1.ResourceList
	limits corev1.ResourceList
}

func projectedAllocation(p corev1.Pod) resource.Object {
	out := object(p.ObjectMeta, string(p.Status.Phase))
	out.NodeName = p.Spec.NodeName
	if p.Spec.NodeName != "" && p.Status.Phase != corev1.PodSucceeded && p.Status.Phase != corev1.PodFailed {
		opts := podresources.PodResourcesOptions{}
		out.Budget = resource.Budget{Request: amounts(podresources.PodRequests(&p, opts)), Limit: amounts(podresources.PodLimits(&p, opts))}
	}
	return out
}

func addAmounts(to corev1.ResourceList, from resource.Amounts) {
	for _, value := range []struct {
		key corev1.ResourceName
		raw string
	}{{corev1.ResourceCPU, from.CPU}, {corev1.ResourceMemory, from.Memory}} {
		q, err := quantityapi.ParseQuantity(value.raw)
		if err == nil {
			total := to[value.key]
			total.Add(q)
			to[value.key] = total
		}
	}
}

func (c *Client) addNodeWorkloads(ctx context.Context, nodes []resource.Object, node string) {
	ctx, cancel := context.WithTimeout(ctx, summaryTimeout)
	defer cancel()
	definition, _ := resource.Pods.Definition()
	path := c.endpoint.Path + definitionRoot(definition) + "/pods"
	result := inventory(c.inventoryPages(ctx, path, node), definition, resource.Scope{Node: node}, projectedAllocation)
	coverage := resource.ReadCoverage{State: string(result.State), Available: result.State == Responded, Partial: result.Truncated || result.State != Responded && len(result.Objects) != 0}
	totals := make(map[string]*workloadTotal)
	for _, pod := range result.Objects {
		if pod.NodeName == "" || pod.Status == string(corev1.PodSucceeded) || pod.Status == string(corev1.PodFailed) {
			continue
		}
		total := totals[pod.NodeName]
		if total == nil {
			total = &workloadTotal{budget: make(corev1.ResourceList), limits: make(corev1.ResourceList)}
			totals[pod.NodeName] = total
		}
		total.count++
		addAmounts(total.budget, pod.Budget.Request)
		addAmounts(total.limits, pod.Budget.Limit)
	}
	for _, n := range nodes {
		workloads := resource.Workloads{ReadCoverage: coverage}
		if total := totals[n.Name]; total != nil {
			workloads.Pods = total.count
			workloads.Budget = resource.Budget{Request: amounts(total.budget), Limit: amounts(total.limits)}
		}
		n.NodeInfo.Workloads = workloads
	}
}
