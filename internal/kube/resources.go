package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/openkubes/ok-fleet/internal/metrics"
	"github.com/openkubes/ok-fleet/internal/resource"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

type Inventory struct {
	Objects     []resource.Object
	PodMetrics  metrics.Feed
	NodeMetrics NodeFeed
	State       State
	Truncated   bool
}

type Details struct {
	Object      resource.Object
	PodMetrics  metrics.Feed
	NodeMetrics NodeFeed
	State       State
}

const Replaced State = "Object changed. Refresh the list."

func definitionRoot(d resource.Definition) string {
	if d.GroupVersion == "v1" {
		return "/api/v1"
	}
	return "/apis/" + d.GroupVersion
}

func (c *Client) inventoryPath(collection resource.Collection, ns, name string) (resource.Definition, string, bool) {
	d, ok := collection.Definition()
	if !ok || collection.Kind == resource.Custom && !slices.Contains(c.custom, collection.Custom.Key) {
		return d, "", false
	}
	root := c.endpoint.Path + definitionRoot(d)
	if d.Namespaced {
		if ns != "" {
			if len(validation.IsDNS1123Label(ns)) != 0 {
				return d, "", false
			}
			root += "/namespaces/" + ns
		} else if name != "" {
			return d, "", false
		}
	}
	root += "/" + d.Plural
	if name != "" {
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return d, "", false
		}
		root += "/" + name
	}
	return d, root, true
}

func (c *Client) inventoryPages(ctx context.Context, path, node string) func(string, any) State {
	return func(token string, into any) State {
		q := url.Values{"limit": {pageLimit}}
		if node != "" {
			q.Set("fieldSelector", "spec.nodeName="+node)
		}
		if token != "" {
			q.Set("continue", token)
		}
		return c.get(ctx, path, q.Encode(), maxPageBytes, into)
	}
}

func (c *Client) Inventory(ctx context.Context, collection resource.Collection, scope resource.Scope) Inventory {
	d, path, ok := c.inventoryPath(collection, scope.Namespace, "")
	if !ok || scope.Node != "" && (collection.Kind != resource.Pods || len(validation.IsDNS1123Subdomain(scope.Node)) != 0) {
		return Inventory{State: Forbidden}
	}
	ctx, cancel := context.WithTimeout(ctx, summaryTimeout)
	defer cancel()
	fetch := c.inventoryPages(ctx, path, scope.Node)
	switch collection.Kind {
	case resource.Pods:
		return inventory(fetch, d, scope, podObject)
	case resource.Nodes:
		return inventory(fetch, d, scope, nodeObject)
	case resource.Deployments:
		return inventory(fetch, d, scope, deploymentObject)
	case resource.Services:
		return inventory(fetch, d, scope, serviceObject)
	case resource.Ingresses:
		return inventory(fetch, d, scope, ingressObject)
	case resource.Namespaces:
		return inventory(fetch, d, scope, namespaceObject)
	case resource.Definitions:
		results := inventory(fetch, d, scope, c.definitionObject)
		if (results.State == Forbidden || results.State == Missing) && len(c.custom) != 0 {
			return c.discoverCustom(ctx, results.State)
		}
		return results
	case resource.Custom:
		return inventory(fetch, d, scope, customObject)
	}
	return Inventory{State: Unexpected}
}

func (c *Client) InventoryWithMetrics(ctx context.Context, collection resource.Collection, scope resource.Scope) Inventory {
	out := c.Inventory(ctx, collection, scope)
	if len(out.Objects) == 0 {
		return out
	}
	switch collection.Kind {
	case resource.Pods:
		out.PodMetrics = c.podFeed(ctx, scope)
	case resource.Nodes:
		out.NodeMetrics = c.nodeFeed(ctx)
		c.addNodeWorkloads(ctx, out.Objects, "")
	case resource.Services:
		c.addServiceEndpoints(ctx, out.Objects, scope.Namespace)
	}
	return out
}

func (c *Client) ObjectWithMetrics(ctx context.Context, collection resource.Collection, key resource.Key) Details {
	out := c.Object(ctx, collection, key)
	if out.State != Responded {
		return out
	}
	switch collection.Kind {
	case resource.Pods:
		out.PodMetrics = c.podUsage(ctx, key)
	case resource.Nodes:
		out.NodeMetrics = c.nodeFeed(ctx)
		c.addNodeWorkloads(ctx, []resource.Object{out.Object}, key.Name)
	case resource.Services:
		objects := []resource.Object{out.Object}
		c.addServiceEndpoints(ctx, objects, key.Namespace)
		out.Object = objects[0]
	}
	return out
}

func (c *Client) Object(ctx context.Context, collection resource.Collection, key resource.Key) Details {
	if key.Name == "" || key.UID == "" {
		return Details{State: Unexpected}
	}
	d, path, ok := c.inventoryPath(collection, key.Namespace, key.Name)
	if !ok {
		return Details{State: Forbidden}
	}
	fetch := func(into any) State { return c.get(ctx, path, "", maxPageBytes, into) }
	switch collection.Kind {
	case resource.Pods:
		return detail(fetch, d, key, podObject)
	case resource.Nodes:
		return detail(fetch, d, key, nodeObject)
	case resource.Deployments:
		return detail(fetch, d, key, deploymentObject)
	case resource.Services:
		return detail(fetch, d, key, serviceObject)
	case resource.Ingresses:
		return detail(fetch, d, key, ingressObject)
	case resource.Namespaces:
		return detail(fetch, d, key, namespaceObject)
	case resource.Definitions:
		return detail(fetch, d, key, c.definitionObject)
	case resource.Custom:
		return detail(fetch, d, key, customObject)
	}
	return Details{State: Unexpected}
}

type envelope struct {
	APIVersion string `json:"apiVersion"`
	Kind       string `json:"kind"`
}

func inventory[T any](fetch func(string, any) State, d resource.Definition, scope resource.Scope, project func(T) resource.Object) Inventory {
	out := Inventory{}
	seen := make(map[string]bool)
	tokens := make(map[string]bool, maxPages)
	token := ""
	for range maxPages {
		var p page[T]
		out.State = fetch(token, &p)
		if out.State != Responded {
			return out
		}
		if p.Kind != d.ListKind || p.APIVersion != d.GroupVersion || p.Items == nil || len(p.Items) > maxPageObjects {
			out.State = Unexpected
			return out
		}
		for _, raw := range p.Items {
			o := project(raw)
			if o.UID == "" || len(validation.IsDNS1123Subdomain(o.Name)) != 0 || seen[o.UID] ||
				scope.Node != "" && o.NodeName != scope.Node ||
				(d.Namespaced && (len(validation.IsDNS1123Label(o.Namespace)) != 0 || scope.Namespace != "" && o.Namespace != scope.Namespace)) ||
				(!d.Namespaced && o.Namespace != "") {
				out.State = Unexpected
				return out
			}
			seen[o.UID] = true
			out.Objects = append(out.Objects, o)
		}
		token = p.Metadata.Continue
		if token == "" {
			return out
		}
		if !validContinuation(token) || tokens[token] {
			out.State = Unexpected
			return out
		}
		tokens[token] = true
	}
	out.Truncated = true
	return out
}

func detail[T any](fetch func(any) State, d resource.Definition, key resource.Key, project func(T) resource.Object) Details {
	// Kubernetes typed objects embed TypeMeta. Read the envelope and the
	// declared object from the same bounded JSON response.
	var raw detailPayload[T]
	state := fetch(&raw)
	if state != Responded {
		return Details{State: state}
	}
	if raw.meta.Kind != d.ItemKind || raw.meta.APIVersion != d.GroupVersion {
		return Details{State: Unexpected}
	}
	o := project(raw.object)
	if o.Key != key {
		return Details{State: Replaced}
	}
	return Details{Object: o, State: Responded}
}

type detailPayload[T any] struct {
	meta   envelope
	object T
}

func (p *detailPayload[T]) UnmarshalJSON(b []byte) error {
	if err := json.Unmarshal(b, &p.meta); err != nil {
		return err
	}
	return json.Unmarshal(b, &p.object)
}

func object(meta metav1.ObjectMeta, state string, fields ...resource.Field) resource.Object {
	return resource.Object{
		Key:     resource.Key{UID: string(meta.UID), Namespace: meta.Namespace, Name: meta.Name},
		Created: meta.CreationTimestamp.Time, Status: state, Fields: fields,
	}
}

func field(label, value string) resource.Field { return resource.Field{Label: label, Value: value} }

func podObject(p corev1.Pod) resource.Object {
	out := object(p.ObjectMeta, string(p.Status.Phase), field("Node", p.Spec.NodeName))
	out.NodeName = p.Spec.NodeName
	out.Fields = append(out.Fields, field("Pod reason", p.Status.Reason), field("Pod message", p.Status.Message))
	if p.Spec.Resources != nil {
		out.Budget = budget(*p.Spec.Resources)
	}
	out.Overhead = amounts(p.Spec.Overhead)
	out.Unhealthy = p.Status.Phase == corev1.PodFailed
	out.Containers = appendContainers(out.Containers, p.Spec.InitContainers, p.Status.InitContainerStatuses, "Init")
	out.Containers = appendContainers(out.Containers, p.Spec.Containers, p.Status.ContainerStatuses, "App")
	for _, c := range p.Spec.EphemeralContainers {
		out.Containers = append(out.Containers, container(c.Name, "Ephemeral", p.Status.EphemeralContainerStatuses))
	}
	var ready, total int
	var restarts int64
	for _, c := range out.Containers {
		if c.Role == "App" || c.Role == "Sidecar" {
			total++
			if c.Ready {
				ready++
			}
		}
		restarts += int64(c.Restarts)
	}
	out.Restarts = restarts
	out.Fields = append(out.Fields, field("Ready", fmt.Sprintf("%d/%d", ready, total)), field("Restarts", fmt.Sprint(restarts)))
	for _, condition := range p.Status.Conditions {
		if condition.Type == corev1.PodReady {
			out.Ready = condition.Status == corev1.ConditionTrue
			out.Unhealthy = out.Unhealthy || condition.Status == corev1.ConditionFalse && p.Status.Phase != corev1.PodSucceeded
		}
		out.Checks = append(out.Checks, resource.Check{Type: string(condition.Type), Status: string(condition.Status), Reason: condition.Reason, Message: condition.Message})
	}
	switch {
	case p.Status.Phase == corev1.PodFailed:
		out.Condition = resource.Failed
	case p.Status.Phase == corev1.PodPending:
		out.Condition = resource.Pending
	case p.Status.Phase == corev1.PodSucceeded || out.Ready:
		out.Condition = resource.Healthy
	case out.Unhealthy:
		out.Condition = resource.Degraded
	}
	return out
}

func appendContainers(rows []resource.Container, specs []corev1.Container, statuses []corev1.ContainerStatus, role string) []resource.Container {
	for _, spec := range specs {
		kind := role
		if role == "Init" && spec.RestartPolicy != nil && *spec.RestartPolicy == corev1.ContainerRestartPolicyAlways {
			kind = "Sidecar"
		}
		c := container(spec.Name, kind, statuses)
		c.Budget = budget(spec.Resources)
		rows = append(rows, c)
	}
	return rows
}

func container(name, role string, statuses []corev1.ContainerStatus) resource.Container {
	out := resource.Container{Name: name, Role: role, State: "Waiting for status"}
	for _, status := range statuses {
		if status.Name != name {
			continue
		}
		out.Ready, out.Restarts = status.Ready, status.RestartCount
		out.LastTermination = termination(status.LastTerminationState.Terminated)
		switch {
		case status.State.Running != nil:
			out.State, out.Started = "Running", status.State.Running.StartedAt.Time
		case status.State.Terminated != nil:
			out.State = "Terminated"
			out.Termination = termination(status.State.Terminated)
			out.Started = status.State.Terminated.StartedAt.Time
		case status.State.Waiting != nil:
			out.State, out.Reason = "Waiting", status.State.Waiting.Reason
		}
		break
	}
	return out
}

func termination(state *corev1.ContainerStateTerminated) *resource.Termination {
	if state == nil {
		return nil
	}
	return &resource.Termination{Reason: state.Reason, ExitCode: state.ExitCode, Finished: state.FinishedAt.Time}
}

func nodeObject(n corev1.Node) resource.Object {
	out := object(n.ObjectMeta, "Unknown")
	for _, c := range n.Status.Conditions {
		out.Checks = append(out.Checks, resource.Check{Type: string(c.Type), Status: string(c.Status), Reason: c.Reason, Message: c.Message})
		if c.Type == corev1.NodeReady {
			switch c.Status {
			case corev1.ConditionTrue:
				out.Status, out.Condition = "Ready", resource.Healthy
			case corev1.ConditionFalse:
				out.Status, out.Condition, out.Unhealthy = "Not ready", resource.Degraded, true
			}
		}
	}
	if n.Spec.Unschedulable {
		out.Fields = append(out.Fields, field("Scheduling", "Cordoned"))
		if out.Condition == resource.Healthy {
			out.Status, out.Condition = "Cordoned", resource.Pending
		}
	}
	var roles []string
	for name := range n.Labels {
		if role, ok := strings.CutPrefix(name, "node-role.kubernetes.io/"); ok && role != "" {
			roles = append(roles, role)
		}
	}
	if role := n.Labels["kubernetes.io/role"]; role != "" {
		roles = append(roles, role)
	}
	slices.Sort(roles)
	out.Allocatable = amounts(n.Status.Allocatable)
	out.NodeInfo = &resource.NodeInfo{
		Roles: strings.Join(slices.Compact(roles), ", "), Version: n.Status.NodeInfo.KubeletVersion,
		Capacity: amounts(n.Status.Capacity), PodCapacity: quantity(n.Status.Capacity, corev1.ResourcePods),
		AllocatablePods: quantity(n.Status.Allocatable, corev1.ResourcePods),
	}
	extended := make(map[corev1.ResourceName]bool)
	for _, values := range []corev1.ResourceList{n.Status.Capacity, n.Status.Allocatable} {
		for name := range values {
			if strings.Contains(string(name), "/") {
				extended[name] = true
			}
		}
	}
	for name := range extended {
		out.NodeInfo.Extended = append(out.NodeInfo.Extended, resource.ResourceCapacity{
			Name: string(name), Capacity: quantity(n.Status.Capacity, name), Allocatable: quantity(n.Status.Allocatable, name),
		})
	}
	slices.SortFunc(out.NodeInfo.Extended, func(a, b resource.ResourceCapacity) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func quantity(list corev1.ResourceList, key corev1.ResourceName) string {
	if q, exists := list[key]; exists {
		return q.String()
	}
	return ""
}

func deploymentObject(d appsv1.Deployment) resource.Object {
	desired := int32(1)
	if d.Spec.Replicas != nil {
		desired = *d.Spec.Replicas
	}
	state, condition := "Progressing", resource.Degraded
	switch {
	case desired == 0:
		state, condition = "Scaled to zero", resource.Neutral
	case d.Status.ObservedGeneration < d.Generation:
		state, condition = "Awaiting observation", resource.Pending
	case d.Status.AvailableReplicas >= desired:
		state, condition = "Available", resource.Healthy
	}
	if condition == resource.Degraded {
		for _, c := range d.Status.Conditions {
			if c.Type == appsv1.DeploymentProgressing && c.Reason == "ProgressDeadlineExceeded" && c.Status == corev1.ConditionFalse {
				state, condition = "Rollout failed", resource.Failed
				break
			}
		}
	}
	out := object(d.ObjectMeta, state, field("Desired", fmt.Sprint(desired)),
		field("Available", fmt.Sprint(d.Status.AvailableReplicas)), field("Ready", fmt.Sprint(d.Status.ReadyReplicas)))
	out.Condition = condition
	out.Unhealthy = condition == resource.Degraded || condition == resource.Failed
	for _, c := range d.Status.Conditions {
		out.Checks = append(out.Checks, resource.Check{Type: string(c.Type), Status: string(c.Status), Reason: c.Reason, Message: c.Message})
	}
	return out
}

func serviceObject(s corev1.Service) resource.Object {
	var ports []string
	for _, p := range s.Spec.Ports {
		port := fmt.Sprintf("%d/%s", p.Port, p.Protocol)
		if p.NodePort != 0 {
			port += fmt.Sprintf(" → %d", p.NodePort)
		}
		ports = append(ports, port)
	}
	external := slices.Clone(s.Spec.ExternalIPs)
	for _, a := range s.Status.LoadBalancer.Ingress {
		external = append(external, a.IP, a.Hostname)
	}
	if s.Spec.ExternalName != "" {
		external = append(external, s.Spec.ExternalName)
	}
	var unique []string
	for _, a := range external {
		if a != "" && !slices.Contains(unique, a) {
			unique = append(unique, a)
		}
	}
	cluster := s.Spec.ClusterIPs
	if len(cluster) == 0 && s.Spec.ClusterIP != "" {
		cluster = []string{s.Spec.ClusterIP}
	}
	return object(s.ObjectMeta, "", field("Type", string(s.Spec.Type)),
		field("Cluster IP", strings.Join(cluster, ", ")), field("External", strings.Join(unique, ", ")),
		field("Ports", strings.Join(ports, ", ")))
}

func ingressObject(i networkingv1.Ingress) resource.Object {
	var hosts []string
	for _, rule := range i.Spec.Rules {
		if rule.Host != "" && !slices.Contains(hosts, rule.Host) {
			hosts = append(hosts, rule.Host)
		}
	}
	var addresses []string
	for _, a := range i.Status.LoadBalancer.Ingress {
		if a.IP != "" {
			addresses = append(addresses, a.IP)
		}
		if a.Hostname != "" {
			addresses = append(addresses, a.Hostname)
		}
	}
	class := ""
	if i.Spec.IngressClassName != nil {
		class = *i.Spec.IngressClassName
	}
	out := object(i.ObjectMeta, "Configured", field("Class", class),
		field("Hosts", strings.Join(hosts, ", ")), field("Addresses", strings.Join(addresses, ", ")))
	if len(addresses) != 0 {
		out.Status = "Address assigned"
	}
	return out
}

func namespaceObject(n corev1.Namespace) resource.Object {
	out := object(n.ObjectMeta, string(n.Status.Phase))
	switch n.Status.Phase {
	case corev1.NamespaceActive:
		out.Condition = resource.Healthy
	case corev1.NamespaceTerminating:
		out.Condition = resource.Pending
	}
	return out
}

type customInstance struct {
	Metadata struct {
		UID, Namespace, Name string
		CreationTimestamp    metav1.Time
	} `json:"metadata"`
}

func customObject(o customInstance) resource.Object {
	return resource.Object{
		Key:     resource.Key{UID: o.Metadata.UID, Namespace: o.Metadata.Namespace, Name: o.Metadata.Name},
		Created: o.Metadata.CreationTimestamp.Time, Status: "Metadata only",
	}
}

type crdDefinition struct {
	Metadata metav1.ObjectMeta `json:"metadata"`
	Spec     struct {
		Group, Scope string
		Names        struct{ Plural, Kind, ListKind string }
		Versions     []struct {
			Name   string
			Served bool
		}
	} `json:"spec"`
}

func (c *Client) definitionObject(crd crdDefinition) resource.Object {
	out := object(crd.Metadata, crd.Spec.Scope, field("API group", crd.Spec.Group), field("Kind", crd.Spec.Names.Kind))
	for _, v := range crd.Spec.Versions {
		if !v.Served {
			continue
		}
		key := resource.CustomKey{Group: crd.Spec.Group, Version: v.Name, Plural: crd.Spec.Names.Plural, Namespaced: crd.Spec.Scope == "Namespaced"}
		kind, list := crd.Spec.Names.Kind, crd.Spec.Names.ListKind
		if list == "" {
			list = kind + "List"
		}
		out.Customs = append(out.Customs, resource.CustomType{
			Key: key, Kind: kind, ListKind: list, Allowed: kind != "" && slices.Contains(c.custom, key),
		})
	}
	return out
}

func (c *Client) discoverCustom(ctx context.Context, failure State) Inventory {
	out := Inventory{State: failure}
	for _, key := range c.custom {
		var list metav1.APIResourceList
		groupVersion := key.Group + "/" + key.Version
		state := c.get(ctx, c.endpoint.Path+"/apis/"+groupVersion, "", maxVersionResponse, &list)
		if state != Responded || list.GroupVersion != groupVersion {
			continue
		}
		for _, r := range list.APIResources {
			if r.Name == key.Plural && r.Namespaced == key.Namespaced && r.Kind != "" && slices.Contains(r.Verbs, "list") {
				out.Objects = append(out.Objects, resource.Object{
					Key:     resource.Key{Name: key.Plural + "." + key.Group},
					Status:  "API discovery",
					Customs: []resource.CustomType{{Key: key, Kind: r.Kind, ListKind: r.Kind + "List", Allowed: true}},
				})
			}
		}
	}
	return out
}

func amounts(list corev1.ResourceList) resource.Amounts {
	var out resource.Amounts
	if q, ok := list[corev1.ResourceCPU]; ok {
		out.CPU = q.String()
	}
	if q, ok := list[corev1.ResourceMemory]; ok {
		out.Memory = q.String()
	}
	return out
}

func budget(r corev1.ResourceRequirements) resource.Budget {
	return resource.Budget{Request: amounts(r.Requests), Limit: amounts(r.Limits)}
}
