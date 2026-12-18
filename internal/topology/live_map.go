package topology

import (
	"encoding/json"
	"sort"
	"strings"

	"github.com/openkubes/ok-fleet/internal/fleet"
)

// live_map decodes the minimal fields the topology view needs from raw watch/list
// objects into small records, and composes them into a ClusterView. It decodes
// only the fields it uses (not full k8s types), keeping ingest light and bounded.

type metaJSON struct {
	UID               string            `json:"uid"`
	Name              string            `json:"name"`
	Namespace         string            `json:"namespace"`
	DeletionTimestamp *string           `json:"deletionTimestamp"`
	Labels            map[string]string `json:"labels"`
	OwnerReferences   []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"ownerReferences"`
}

type nodeRec struct {
	name            string
	roles           []string
	ready, cordoned bool
}

type podRec struct {
	uid, name, namespace       string
	node, ownerKind, ownerName string
	revision, reason           string
	phase                      Phase
	ready, terminating         bool
}

func decodeNode(raw []byte) (nodeRec, bool) {
	var n struct {
		Metadata metaJSON `json:"metadata"`
		Spec     struct {
			Unschedulable bool `json:"unschedulable"`
		} `json:"spec"`
		Status struct {
			Conditions []struct {
				Type   string `json:"type"`
				Status string `json:"status"`
			} `json:"conditions"`
		} `json:"status"`
	}
	if json.Unmarshal(raw, &n) != nil || n.Metadata.Name == "" {
		return nodeRec{}, false
	}
	rec := nodeRec{name: n.Metadata.Name, cordoned: n.Spec.Unschedulable}
	for label := range n.Metadata.Labels {
		if role, ok := strings.CutPrefix(label, "node-role.kubernetes.io/"); ok && role != "" {
			rec.roles = append(rec.roles, role)
		}
	}
	sort.Strings(rec.roles)
	for _, c := range n.Status.Conditions {
		if c.Type == "Ready" {
			rec.ready = c.Status == "True"
		}
	}
	return rec, true
}

func decodePod(raw []byte) (podRec, bool) {
	var p struct {
		Metadata metaJSON `json:"metadata"`
		Spec     struct {
			NodeName string `json:"nodeName"`
		} `json:"spec"`
		Status struct {
			Phase      string `json:"phase"`
			Reason     string `json:"reason"`
			Conditions []struct {
				Type   string `json:"type"`
				Status string `json:"status"`
				Reason string `json:"reason"`
			} `json:"conditions"`
			ContainerStatuses []struct {
				State struct {
					Waiting *struct {
						Reason string `json:"reason"`
					} `json:"waiting"`
				} `json:"state"`
			} `json:"containerStatuses"`
		} `json:"status"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Metadata.Name == "" {
		return podRec{}, false
	}
	uid := p.Metadata.UID
	if uid == "" {
		uid = p.Metadata.Namespace + "/" + p.Metadata.Name
	}
	rec := podRec{
		uid: uid, name: p.Metadata.Name, namespace: p.Metadata.Namespace,
		node: p.Spec.NodeName, revision: p.Metadata.Labels["pod-template-hash"],
		terminating: p.Metadata.DeletionTimestamp != nil,
	}
	if len(p.Metadata.OwnerReferences) > 0 {
		rec.ownerKind = p.Metadata.OwnerReferences[0].Kind
		rec.ownerName = p.Metadata.OwnerReferences[0].Name
	}
	switch p.Status.Phase {
	case "Pending":
		rec.phase = PhasePending
	case "Running":
		rec.phase = PhaseRunning
	case "Succeeded":
		rec.phase = PhaseSucceeded
	case "Failed":
		rec.phase = PhaseFailed
	default:
		rec.phase = PhasePending
	}
	for _, c := range p.Status.Conditions {
		if c.Type == "Ready" {
			rec.ready = c.Status == "True"
		}
	}
	rec.reason = p.Status.Reason
	if rec.reason == "" {
		for _, cs := range p.Status.ContainerStatuses {
			if cs.State.Waiting != nil && cs.State.Waiting.Reason != "" {
				rec.reason = cs.State.Waiting.Reason
				break
			}
		}
	}
	if rec.reason == "" && rec.phase == PhasePending {
		for _, c := range p.Status.Conditions {
			if c.Type == "PodScheduled" && c.Status != "True" && c.Reason != "" {
				rec.reason = c.Reason
			}
		}
	}
	return rec, true
}

// buildClusterView composes a ClusterView from the per-resource record caches. It
// never presents a budget- or RBAC-truncated view as complete: a Partial sync
// state is carried through, and pending pods keep their scheduler reason.
func buildClusterView(id fleet.ID, name string, watch WatchHealth, sync SyncState, note string, nodes map[string]nodeRec, pods map[string]podRec) ClusterView {
	cv := ClusterView{ID: id, Name: name, Watch: watch, Sync: sync, Metrics: FeedAbsent, Note: note}

	byNode := map[string][]Pod{}
	var unsched []Pod
	for _, p := range pods {
		tp := Pod{
			UID: p.uid, Name: p.name, Namespace: p.namespace,
			OwnerKind: p.ownerKind, OwnerName: p.ownerName, Revision: p.revision,
			Phase: p.phase, Ready: p.ready, Terminating: p.terminating, Reason: p.reason,
		}
		if p.node == "" {
			if p.phase == PhasePending {
				unsched = append(unsched, tp)
			}
			continue
		}
		byNode[p.node] = append(byNode[p.node], tp)
	}
	for node := range byNode {
		sort.Slice(byNode[node], func(i, j int) bool { return byNode[node][i].UID < byNode[node][j].UID })
	}
	sort.Slice(unsched, func(i, j int) bool { return unsched[i].UID < unsched[j].UID })

	// Emit the union of observed nodes and nodes referenced by pods, so a pod on
	// a not-yet-observed node is never silently dropped.
	nameSet := make(map[string]bool, len(nodes)+len(byNode))
	for n := range nodes {
		nameSet[n] = true
	}
	for n := range byNode {
		nameSet[n] = true
	}
	names := make([]string, 0, len(nameSet))
	for n := range nameSet {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		node := Node{Name: n, CPU: Meter{State: FeedAbsent}, Mem: Meter{State: FeedAbsent}, Pods: byNode[n]}
		if rec, known := nodes[n]; known {
			node.Roles, node.Ready, node.Cordoned = rec.roles, rec.ready, rec.cordoned
		}
		cv.Nodes = append(cv.Nodes, node)
	}
	cv.Unscheduled = unsched
	return cv
}
