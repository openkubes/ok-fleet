// Package topology holds the read-only observation model for the Run 7 live
// multi-cluster topology view. It is a plain data model: no client-go or
// Bubble Tea types leak into it, so the deterministic fixture source and a
// future live source are interchangeable, and the view is testable without a
// cluster.
//
// Integrity rules this model exists to uphold (see docs/run-7):
//   - identity is cluster / node / pod UID; names are never conflated;
//   - the blue-green active backend is derived only from the observed Service
//     selector and EndpointSlice membership — traffic share is never inferred;
//   - a drained pod's replacement is a new pod UID, correlated by owner and
//     revision — never presented as a live migration;
//   - stale, restricted and disconnected observations are explicit.
package topology

import (
	"time"

	"github.com/openkubes/ok-fleet/internal/fleet"
)

// WatchHealth is the observed state of a cluster's observation stream.
type WatchHealth string

const (
	WatchLive         WatchHealth = "Live"
	WatchReconnecting WatchHealth = "Reconnecting"
	WatchRestricted   WatchHealth = "Restricted" // RBAC denied part of the read
	WatchDisconnected WatchHealth = "Disconnected"
)

// FeedState is the freshness of an optional data feed (e.g. metrics).
type FeedState string

const (
	FeedFresh  FeedState = "Fresh"
	FeedStale  FeedState = "Stale"
	FeedAbsent FeedState = "Absent"
	// FeedRestricted: the feed's optional read is not granted (RBAC).
	FeedRestricted FeedState = "Restricted"
)

// KubeVirtState is whether a cluster serves KubeVirt and whether its virtual
// machines are readable. Empty when VMs are not observed (workload topology).
type KubeVirtState string

const (
	KubeVirtSyncing     KubeVirtState = "Syncing"
	KubeVirtLive        KubeVirtState = "Live"
	KubeVirtAbsent      KubeVirtState = "Absent"      // kubevirt.io/v1 is not served
	KubeVirtRestricted  KubeVirtState = "Restricted"  // RBAC denies the VM reads
	KubeVirtUnavailable KubeVirtState = "Unavailable" // read failing; retrying
)

// SyncState is the cache-synchronisation state of a cluster's observation,
// independent of connection health and metrics freshness (ADR-002 §3, GPT G5).
// Added in Run 7B; the Run 7A fixtures leave it empty (treated as synced).
type SyncState string

const (
	SyncSyncing SyncState = "Syncing" // initial list not complete
	SyncSynced  SyncState = "Synced"  // caught up
	SyncPartial SyncState = "Partial" // a budget or RBAC limit truncated the view
)

// Phase is the observed pod phase, narrowed to what the view distinguishes.
type Phase string

const (
	PhasePending   Phase = "Pending"
	PhaseRunning   Phase = "Running"
	PhaseSucceeded Phase = "Succeeded"
	PhaseFailed    Phase = "Failed"
)

// RevState is the observed state of one revision (ReplicaSet) of a workload.
type RevState string

const (
	RevRollingOut   RevState = "RollingOut"
	RevActive       RevState = "Active"
	RevSuperseded   RevState = "Superseded"
	RevScaledToZero RevState = "ScaledToZero"
)

// EventKind is the narrowed set of timeline events the view renders.
type EventKind string

const (
	EventScheduled       EventKind = "Scheduled"
	EventReady           EventKind = "Ready"
	EventEndpointChanged EventKind = "EndpointChanged"
	EventTerminated      EventKind = "Terminated"
	EventPending         EventKind = "Pending"
	EventStale           EventKind = "Stale"
)

// Snapshot is a coalesced, point-in-time view of the observed fleet.
type Snapshot struct {
	Observed time.Time
	Clusters []ClusterView
}

// ClusterView is one cluster's observed topology.
type ClusterView struct {
	ID          fleet.ID
	Name        string
	Watch       WatchHealth
	Sync        SyncState // cache-sync state; empty on Run 7A fixtures (treated as synced)
	Metrics     FeedState
	Nodes       []Node
	Unscheduled []Pod // pending pods with no assigned node
	Workloads   []Workload
	Services    []Service
	Events      []Event
	// Note carries a verbatim, observed reason when Watch is Restricted or
	// Disconnected (e.g. an RBAC message). Empty otherwise.
	Note string

	// KubeVirt virtual machines (VM topology only). KubeVirt does not affect
	// Watch: a cluster without KubeVirt is healthy, it just has no VMs.
	KubeVirt     KubeVirtState
	KubeVirtNote string
	VMs          []VM
	Guest        FeedState // virt-handler VM metrics (optional pods/proxy read)
	GuestNote    string
	Launcher     FeedState // virt-launcher Pod usage (metrics.k8s.io)

	// GPU visibility (GPU topology only).
	GPUObserved bool
	GPUHosts    []GPUHost
	DCGM        FeedState // physical GPU metrics (trusted DCGM exporters)
	DCGMNote    string
	HAMi        FeedState // virtual GPU metrics (trusted HAMi monitors)
	HAMiNote    string
	GPUTrusted  []string // namespaces trusted for GPU exporters
}

// VM is one KubeVirt virtual machine: a VirtualMachine joined by UID with its
// VirtualMachineInstance, or a standalone VMI. It appears exactly once, also
// during a live migration.
type VM struct {
	Namespace, Name string
	UID             string // VirtualMachine UID, or the VMI UID of a standalone VMI
	VMIUID          string // "" when no instance exists (stopped)
	Standalone      bool   // a VMI without a VirtualMachine
	Status          string // KubeVirt printableStatus (or VMI phase), verbatim
	Ready           bool
	RunStrategy     string
	Host            string // VMI status.nodeName; "" when not placed on a node
	MigratingTo     string // target node of a live migration in progress
	Terminating     bool
	Created         time.Time
	VCPUs           int     // configured; 0 when not specified (e.g. instancetype) and not running
	MemoryGiB       float64 // configured guest memory; 0 when unknown
	Instancetype    string
	GuestAgent      bool
	Reason          string
	Launcher        string // virt-launcher Pod on Host
	// Observed VM utilization from KubeVirt (virt-handler): CPU is vCPU time
	// used / configured vCPUs; Mem is guest memory in use / guest memory total
	// (balloon statistics). ResidentGiB is the VM process's host memory.
	CPU, Mem    Meter
	ResidentGiB float64
	// Launcher Pod resource usage (metrics.k8s.io), never guest utilization.
	// Allocatable is 0: shown as absolute values.
	LauncherCPU, LauncherMem Meter
}

// Meter is a used/allocatable measure with its own freshness.
type Meter struct {
	Used, Allocatable float64
	Unit              string // "cores", "GiB"
	State             FeedState
}

// Percent returns used/allocatable in [0,100], or -1 when it cannot be computed.
func (m Meter) Percent() int {
	if m.State != FeedFresh || m.Allocatable <= 0 {
		return -1
	}
	p := int((m.Used / m.Allocatable) * 100)
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

// Node is an observed node and the pods scheduled on it.
type Node struct {
	Name       string
	Roles      []string
	Ready      bool
	Cordoned   bool   // SchedulingDisabled — an observed condition, not an ok2 action
	ProviderID string // spec.providerID, verbatim (cross-cluster correlation)
	CPU, Mem   Meter
	Pods       []Pod
}

// Pod is identified by UID and never conflated with another.
type Pod struct {
	UID         string
	Name        string
	Namespace   string
	OwnerKind   string
	OwnerName   string
	Revision    string // pod-template-hash / revision label, when present
	Phase       Phase
	Ready       bool
	Terminating bool
	Reason      string // scheduler/waiting reason, verbatim; "" when none
}

// Workload is an observed Deployment with its revision ladder.
type Workload struct {
	Namespace   string
	Name        string
	Strategy    string // "RollingUpdate", "Recreate", "BlueGreen" (rollout CRD, optional)
	Desired     int
	Updated     int
	Available   int
	Unavailable int
	Revisions   []Revision // newest first
}

// Revision is one observed ReplicaSet of a workload.
type Revision struct {
	Short   string // "r12"
	Hash    string // pod-template-hash
	Image   string
	Desired int
	State   RevState
}

// Service carries the observed selector and endpoint membership. The active
// backend is derived ONLY from these — never from pod counts or guessed traffic.
type Service struct {
	Namespace string
	Name      string
	Selector  map[string]string
	Endpoints []Endpoint
	ActiveRev string // revision backing the current endpoints (observed)
	PrevRev   string // previously observed backing revision, for the change note
	ChangedAt time.Time
}

// Endpoint is one observed EndpointSlice member.
type Endpoint struct {
	PodUID string
	Ready  bool
}

// Event is one coalesced timeline entry.
type Event struct {
	At   time.Time
	Kind EventKind
	Ref  string // pod UID / service / cluster
	Note string
}

// ReadyEndpoints returns the count of ready observed endpoints.
func (s Service) ReadyEndpoints() int {
	n := 0
	for _, e := range s.Endpoints {
		if e.Ready {
			n++
		}
	}
	return n
}

// Switched reports whether the active backend differs from the previously
// observed one. It is a statement about observed endpoint membership only.
func (s Service) Switched() bool {
	return s.PrevRev != "" && s.PrevRev != s.ActiveRev
}
