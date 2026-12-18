package metrics

import (
	"math/big"
	"time"

	"github.com/openkubes/ok-fleet/internal/resource"
)

type Coverage struct {
	Used, Allocated Value
	Observed        int
}

func (c Coverage) Percent() Value { return Ratio(c.Used, c.Allocated) }

// NodeMeasures keeps the denominator and observation state for a single node.
func NodeMeasures(node resource.Object, sample Sample, now time.Time) NodeReport {
	cpu, memory := usage(sample, node.Created, now)
	return NodeReport{
		CPU:    Coverage{Used: cpu, Allocated: Quantity(node.Allocatable.CPU, Unset)},
		Memory: Coverage{Used: memory, Allocated: Quantity(node.Allocatable.Memory, Unset)},
	}
}

type nodeObservation struct {
	allocated resource.Amounts
	created   time.Time
	sample    Sample
}

type NodeReport struct {
	CPU, Memory  Coverage
	Expected     int
	Complete     bool
	FeedState    string
	Oldest       time.Time
	observations []nodeObservation
}

func (r *NodeReport) Add(n resource.Object, sample Sample, now time.Time) {
	r.Expected++
	observation := nodeObservation{n.Allocatable, n.Created, sample}
	r.observations = append(r.observations, observation)
	r.measure(observation, now)
}

func (r *NodeReport) measure(o nodeObservation, now time.Time) {
	cpu, memory := usage(o.sample, o.created, now)
	cpuOK := r.CPU.add(cpu, Quantity(o.allocated.CPU, Unset))
	memOK := r.Memory.add(memory, Quantity(o.allocated.Memory, Unset))
	if (cpuOK || memOK) && (r.Oldest.IsZero() || o.sample.At.Before(r.Oldest)) {
		r.Oldest = o.sample.At
	}
}

func (c *Coverage) add(used, allocated Value) bool {
	if !used.Current() || !allocated.Positive() {
		return false
	}
	c.Used = plus(c.Used, used)
	c.Allocated = plus(c.Allocated, allocated)
	c.Observed++
	return true
}

func plus(a, b Value) Value {
	if !a.Current() {
		return b
	}
	if !b.Current() {
		return a
	}
	return Value{State: Valid, Number: new(big.Rat).Add(a.Number, b.Number)}
}

func (r NodeReport) Current(now time.Time) NodeReport {
	if r.Oldest.IsZero() || SampleAge(r.Oldest, now) == Valid {
		return r
	}
	fresh := NodeReport{Expected: r.Expected, FeedState: r.FeedState, observations: r.observations}
	for _, o := range r.observations {
		fresh.measure(o, now)
	}
	for _, pair := range []struct {
		current *Coverage
		last    Coverage
	}{{&fresh.CPU, r.CPU}, {&fresh.Memory, r.Memory}} {
		if pair.current.Observed == 0 && pair.last.Observed != 0 {
			*pair.current = pair.last
			pair.current.Used.State, pair.current.Observed = Stale, 0
		}
	}
	fresh.Complete = r.Complete && fresh.CPU.Observed == r.Expected && fresh.Memory.Observed == r.Expected
	return fresh
}

func (r *NodeReport) Combine(other NodeReport, now time.Time) {
	other = other.Current(now)
	if other.CPU.Used.Current() {
		r.CPU.Used = plus(r.CPU.Used, other.CPU.Used)
		r.CPU.Allocated = plus(r.CPU.Allocated, other.CPU.Allocated)
	}
	r.CPU.Observed += other.CPU.Observed
	if other.Memory.Used.Current() {
		r.Memory.Used = plus(r.Memory.Used, other.Memory.Used)
		r.Memory.Allocated = plus(r.Memory.Allocated, other.Memory.Allocated)
	}
	r.Memory.Observed += other.Memory.Observed
	r.Expected += other.Expected
	r.Complete = r.Complete && other.Complete
}
