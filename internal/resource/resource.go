// Package resource defines the read-only inventory and display snapshots.
package resource

import (
	"fmt"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/util/validation"
)

type Kind string

const (
	Pods        Kind = "Pods"
	Nodes       Kind = "Nodes"
	Deployments Kind = "Deployments"
	Services    Kind = "Services"
	Namespaces  Kind = "Namespaces"
	Ingresses   Kind = "Ingresses"
	Definitions Kind = "CRDs"
	Custom      Kind = "Custom resources"
)

func Builtins() []Kind {
	return []Kind{Pods, Nodes, Deployments, Services, Namespaces, Definitions, Ingresses}
}

type Definition struct {
	GroupVersion, Plural, ListKind, ItemKind string
	Namespaced                               bool
}

func (k Kind) Definition() (Definition, bool) {
	switch k {
	case Pods:
		return Definition{"v1", "pods", "PodList", "Pod", true}, true
	case Nodes:
		return Definition{"v1", "nodes", "NodeList", "Node", false}, true
	case Deployments:
		return Definition{"apps/v1", "deployments", "DeploymentList", "Deployment", true}, true
	case Services:
		return Definition{"v1", "services", "ServiceList", "Service", true}, true
	case Ingresses:
		return Definition{"networking.k8s.io/v1", "ingresses", "IngressList", "Ingress", true}, true
	case Namespaces:
		return Definition{"v1", "namespaces", "NamespaceList", "Namespace", false}, true
	case Definitions:
		return Definition{"apiextensions.k8s.io/v1", "customresourcedefinitions", "CustomResourceDefinitionList", "CustomResourceDefinition", false}, true
	default:
		return Definition{}, false
	}
}

type CustomKey struct {
	Group, Version, Plural string
	Namespaced             bool
}

func ParseCustomKey(value string) (CustomKey, error) {
	gvr, scope, ok := strings.Cut(value, "@")
	parts := strings.Split(gvr, "/")
	if !ok || len(parts) != 3 || (scope != "namespaced" && scope != "cluster") {
		return CustomKey{}, fmt.Errorf("expected GROUP/VERSION/RESOURCE@namespaced or @cluster")
	}
	c := CustomKey{parts[0], parts[1], parts[2], scope == "namespaced"}
	if !c.Valid() {
		return CustomKey{}, fmt.Errorf("invalid custom resource identity")
	}
	return c, nil
}

func (c CustomKey) Valid() bool {
	return strings.Contains(c.Group, ".") &&
		!strings.HasSuffix(c.Group, ".k8s.io") && !strings.HasSuffix(c.Group, ".kubernetes.io") &&
		len(validation.IsDNS1123Subdomain(c.Group)) == 0 &&
		len(validation.IsDNS1123Label(c.Version)) == 0 && len(validation.IsDNS1123Label(c.Plural)) == 0
}

func (c CustomKey) String() string { return c.Group + "/" + c.Version + "/" + c.Plural }

type CustomType struct {
	Key            CustomKey
	Kind, ListKind string
	Allowed        bool
}

func (t CustomType) Definition() Definition {
	return Definition{t.Key.Group + "/" + t.Key.Version, t.Key.Plural, t.ListKind, t.Kind, t.Key.Namespaced}
}

type Collection struct {
	Kind   Kind
	Custom CustomType
}

func (c Collection) Label() string {
	if c.Kind == Custom {
		return c.Custom.Key.Plural
	}
	return string(c.Kind)
}

func (c Collection) Definition() (Definition, bool) {
	if c.Kind == Custom {
		return c.Custom.Definition(), c.Custom.Allowed
	}
	return c.Kind.Definition()
}

// Scope uses an empty namespace for an explicit all-namespaces list.
type Scope struct {
	Namespace string
	Node      string
}

type Key struct {
	UID, Namespace, Name string
}

type Field struct{ Label, Value string }

type Amounts struct {
	CPU, Memory string
}

type Budget struct {
	Request, Limit Amounts
}

type Container struct {
	Name, Role, State            string
	Reason                       string
	Termination, LastTermination *Termination
	Ready                        bool
	Restarts                     int32
	Started                      time.Time
	Budget                       Budget
}

type Termination struct {
	Reason   string
	ExitCode int32
	Finished time.Time
}

type Condition uint8

const (
	Neutral Condition = iota
	Healthy
	Degraded
	Pending
	Failed
)

// ReadCoverage describes auxiliary API evidence independently of the object.
type ReadCoverage struct {
	State              string
	Available, Partial bool
}

type Endpoints struct {
	ReadCoverage
	Ready, Total int
}

type Workloads struct {
	ReadCoverage
	Pods   int
	Budget Budget
}

type ResourceCapacity struct {
	Name, Capacity, Allocatable string
}

type NodeInfo struct {
	Roles, Version  string
	Capacity        Amounts
	PodCapacity     string
	AllocatablePods string
	Extended        []ResourceCapacity
	Workloads       Workloads
}

type Check struct{ Type, Status, Reason, Message string }

// Object deliberately exposes only structured display fields.
type Object struct {
	Key
	Created               time.Time
	Status, NodeName      string
	Condition             Condition
	Fields                []Field
	Checks                []Check
	Endpoints             Endpoints
	NodeInfo              *NodeInfo
	Containers            []Container
	Customs               []CustomType
	Budget                Budget
	Overhead, Allocatable Amounts
	Ready, Unhealthy      bool
	Restarts              int64
}

func (o Object) Field(label string) string {
	for _, f := range o.Fields {
		if f.Label == label {
			return f.Value
		}
	}
	return ""
}
