package metrics

import (
	"time"

	"github.com/openkubes/ok-fleet/internal/resource"
)

const Freshness = 60 * time.Second

type Sample struct {
	At     time.Time
	Window time.Duration
	Usage  resource.Amounts
}

type PodSample struct {
	At         time.Time
	Window     time.Duration
	Containers map[string]resource.Amounts
}

type Feed struct {
	State   string
	Partial bool
	Pods    map[Name]PodSample
}

type Name struct{ Namespace, Name string }

type Measure struct {
	Usage, Request, Limit Value
	ByRequest, ByLimit    Value
}

type PodReport struct {
	CPU, Memory                           Measure
	Containers                            map[string]ContainerReport
	Expected, ObservedCPU, ObservedMemory int
	SampleAt                              time.Time
}

type ContainerReport struct {
	CPU, Memory Measure
}

func SampleAge(at, now time.Time) State {
	switch {
	case at.IsZero(), at.After(now.Add(5 * time.Second)):
		return Missing
	case now.Sub(at) >= Freshness:
		return Stale
	default:
		return Valid
	}
}

func usage(sample Sample, birth, now time.Time) (Value, Value) {
	state := SampleAge(sample.At, now)
	if state == Missing {
		return status(state), status(state)
	}
	if birth.IsZero() || sample.At.Before(birth) || sample.Window <= 0 {
		return status(Missing), status(Missing)
	}
	mem := Quantity(sample.Usage.Memory, Missing)
	if mem.Current() {
		mem.State = state
	}
	if sample.At.Add(-sample.Window).Before(birth) {
		return status(Missing), mem
	}
	cpu := Quantity(sample.Usage.CPU, Missing)
	if cpu.Current() {
		cpu.State = state
	}
	return cpu, mem
}

func measure(used Value, request, limit string) Measure {
	r, l := Quantity(request, Unset), Quantity(limit, Unset)
	return Measure{used, r, l, Ratio(used, r), Ratio(used, l)}
}

func Pod(p resource.Object, feed Feed, now time.Time) PodReport {
	sample := feed.Pods[Name{p.Namespace, p.Name}]
	out := PodReport{SampleAt: sample.At, Containers: make(map[string]ContainerReport)}
	var cpu, mem []Measure
	for _, c := range p.Containers {
		cpuUse, memUse := usage(Sample{
			At: sample.At, Window: sample.Window, Usage: sample.Containers[c.Name],
		}, newest(c.Started, p.Created), now)
		if c.Started.IsZero() {
			cpuUse, memUse = status(Missing), status(Missing)
		}
		r := ContainerReport{
			CPU:    measure(cpuUse, c.Budget.Request.CPU, c.Budget.Limit.CPU),
			Memory: measure(memUse, c.Budget.Request.Memory, c.Budget.Limit.Memory),
		}
		out.Containers[c.Name] = r
		if (c.Role == "App" || c.Role == "Sidecar") && c.State == "Running" {
			out.Expected++
			if cpuUse.Current() {
				out.ObservedCPU++
			}
			if memUse.Current() {
				out.ObservedMemory++
			}
			cpu, mem = append(cpu, r.CPU), append(mem, r.Memory)
		}
	}
	out.CPU = aggregate(cpu, out.ObservedCPU, SampleAge(sample.At, now))
	out.Memory = aggregate(mem, out.ObservedMemory, SampleAge(sample.At, now))
	return out
}

func newest(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func aggregate(group []Measure, observed int, sampleState State) Measure {
	var used, requested, limited []Value
	failure := Missing
	if observed > 0 && observed < len(group) {
		failure = Partial
	} else if sampleState == Stale {
		failure = Stale
	}
	for _, m := range group {
		used = append(used, m.Usage)
		// A zero denominator must not silently contribute zero to cohort
		// accounting. Render the aggregate denominator as unset instead.
		if m.Request.Positive() {
			requested = append(requested, m.Request)
		}
		if m.Limit.Positive() {
			limited = append(limited, m.Limit)
		}
	}
	r, l := status(Unset), status(Unset)
	if len(requested) == len(group) {
		r = sum(requested, Unset)
	}
	if len(limited) == len(group) {
		l = sum(limited, Unset)
	}
	u := sum(used, failure)
	if failure == Stale && len(used) > 0 {
		known := make([]Value, 0, len(used))
		for _, v := range used {
			if v.State == Stale && v.Number != nil {
				known = append(known, Value{State: Valid, Number: v.Number})
			}
		}
		if len(known) == len(used) {
			u = sum(known, Stale)
			u.State = Stale
		}
	}
	return Measure{u, r, l, Ratio(u, r), Ratio(u, l)}
}

// MissingBudget checks admitted specs independently of Metrics API access.
func MissingBudget(p resource.Object, limits bool) bool {
	for _, c := range p.Containers {
		if c.Role != "App" && c.Role != "Sidecar" {
			continue
		}
		b := c.Budget.Request
		if limits {
			b = c.Budget.Limit
		}
		if !Quantity(b.CPU, Unset).Positive() || !Quantity(b.Memory, Unset).Positive() {
			return true
		}
	}
	return false
}
