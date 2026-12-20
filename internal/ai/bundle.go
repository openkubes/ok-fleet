// Package ai turns deterministic findings into an explanation request for an
// optional, explicitly configured language model. It only ever sends a bounded,
// redacted evidence bundle the operator has previewed; it never executes
// anything and has no access to clusters, credentials or a shell.
package ai

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/openkubes/ok-fleet/internal/diagnose"
)

// Level is how much identifying detail leaves the workstation.
type Level string

const (
	// Findings sends rules, kinds, states and numbers; every name is replaced
	// by a pseudonym (cluster-1, node-2, …) kept only locally.
	Findings Level = "findings"
	// Names sends real object and cluster names.
	Names Level = "names"
)

const maxBundleFindings = 40

// Bundle is exactly what is sent (as JSON). It never contains kubeconfig
// paths, contexts, server URLs, credentials, IPs, labels, annotations,
// environment variables, logs, event messages or commands.
type Bundle struct {
	Level    Level           `json:"share_level"`
	Findings []BundleFinding `json:"findings"`
	Coverage []BundleGap     `json:"coverage,omitempty"`
}

type BundleFinding struct {
	ID       string       `json:"id"`
	Rule     string       `json:"rule"`
	Meaning  string       `json:"meaning"`
	Severity string       `json:"severity"`
	Subject  string       `json:"subject"`
	Evidence []BundleFact `json:"evidence"`
	Related  []string     `json:"related,omitempty"`
}

type BundleFact struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
	Key     string `json:"key"`
	Value   string `json:"value"`
	Source  string `json:"source"`
	State   string `json:"state,omitempty"`
}

type BundleGap struct {
	Cluster string `json:"cluster"`
	Area    string `json:"area"`
	State   string `json:"state"`
}

// Pseudonyms maps real references to stable local pseudonyms and back.
type Pseudonyms struct {
	level   Level
	forward map[string]string
	reverse map[string]string
	counts  map[string]int
}

func newPseudonyms(level Level) *Pseudonyms {
	return &Pseudonyms{level: level, forward: map[string]string{}, reverse: map[string]string{}, counts: map[string]int{}}
}

func (p *Pseudonyms) name(kind, real string) string {
	if p.level == Names || real == "" {
		return real
	}
	prefix := strings.ToLower(strings.ReplaceAll(kind, " ", ""))
	key := prefix + "\x00" + real
	if v, ok := p.forward[key]; ok {
		return v
	}
	p.counts[prefix]++
	v := fmt.Sprintf("%s-%d", prefix, p.counts[prefix])
	p.forward[key], p.reverse[v] = v, real
	return v
}

func (p *Pseudonyms) ref(r diagnose.Ref) string {
	if r.Kind == "Cluster" {
		return "Cluster " + p.name("cluster", r.Name)
	}
	s := r.Kind + " " + p.name("cluster", r.Cluster) + "/"
	if r.Namespace != "" {
		s += p.name("namespace", r.Namespace) + "/"
	}
	return s + p.name(r.Kind, r.Name)
}

// pseudo matches a pseudonym, also when a model writes it with a Unicode
// hyphen (U+2010–U+2013, U+2212).
var pseudo = regexp.MustCompile(`\b[a-z]+[-\x{2010}\x{2011}\x{2012}\x{2013}\x{2212}]\d+\b`)

// Reveal replaces pseudonyms in a model answer with the real names (locally).
func (p *Pseudonyms) Reveal(text string) string {
	if p.level == Names {
		return text
	}
	return pseudo.ReplaceAllStringFunc(text, func(s string) string {
		plain := strings.Map(func(r rune) rune {
			if r >= 0x2010 && r <= 0x2013 || r == 0x2212 {
				return '-'
			}
			return r
		}, s)
		if real, ok := p.reverse[plain]; ok {
			return real
		}
		return s
	})
}

// Build bundles the selected findings (all when ids is empty) at level.
func Build(r diagnose.Report, ids []string, level Level) (Bundle, *Pseudonyms) {
	p := newPseudonyms(level)
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	b := Bundle{Level: level}
	clusters := map[string]bool{}
	for _, f := range r.Findings {
		if len(want) > 0 && !want[f.ID] || len(b.Findings) >= maxBundleFindings {
			continue
		}
		clusters[f.Subject.Cluster] = true
		bf := BundleFinding{ID: f.ID, Rule: f.Rule, Meaning: diagnose.Rules[f.Rule], Severity: f.Severity.String(), Subject: p.ref(f.Subject)}
		for _, fact := range f.Facts {
			bf.Evidence = append(bf.Evidence, BundleFact{ID: fact.ID, Subject: p.ref(fact.Subject), Key: fact.Key, Value: fact.Value, Source: fact.Source, State: fact.State})
		}
		for _, rel := range f.Related {
			bf.Related = append(bf.Related, p.ref(rel))
		}
		b.Findings = append(b.Findings, bf)
	}
	for _, g := range r.Coverage {
		if len(want) == 0 || clusters[g.Cluster] {
			b.Coverage = append(b.Coverage, BundleGap{Cluster: p.name("cluster", g.Cluster), Area: g.Area, State: g.State})
		}
	}
	return b, p
}

// JSON is the exact payload text that is previewed and sent.
func (b Bundle) JSON() string {
	out, _ := json.MarshalIndent(b, "", "  ")
	return string(out)
}

// evidenceIDs lists the bundle's evidence IDs.
func (b Bundle) evidenceIDs() map[string]bool {
	out := map[string]bool{}
	for _, f := range b.Findings {
		out[f.ID] = true
		for _, e := range f.Evidence {
			out[e.ID] = true
		}
	}
	return out
}

var cited = regexp.MustCompile(`\b[EF]\d+\b`)

// Check returns the evidence IDs an answer cites that are not in the bundle,
// and whether it cites any at all.
func (b Bundle) Check(answer string) (unknown []string, citesAny bool) {
	known := b.evidenceIDs()
	seen := map[string]bool{}
	for _, id := range cited.FindAllString(answer, -1) {
		citesAny = true
		if !known[id] && !seen[id] {
			seen[id] = true
			unknown = append(unknown, id)
		}
	}
	sort.Strings(unknown)
	return unknown, citesAny
}

// System is the fixed instruction sent with every bundle.
const System = `You help a Kubernetes operator interpret deterministic diagnostic findings from a read-only fleet viewer.
The user message is a JSON evidence bundle. Findings have IDs (F1…), evidence has IDs (E1…); "coverage" lists areas that could not be observed.
Answer in Markdown with exactly three short sections:
## Observed
Only facts from the bundle, each with its evidence ID in brackets, for example [E3].
## Likely causes
Hypotheses, clearly worded as such ("may", "could"), each tied to the evidence it rests on. Say when evidence or coverage is insufficient.
## Read-only checks
At most four checks, described in words. Do not write kubectl or shell commands: the operator has verified commands for each finding.
Use only the bundle. Never claim to have run anything or changed anything; never suggest destructive actions.
Names may be pseudonyms such as node-2; write them exactly as given, with plain ASCII hyphens. At most 180 words.`
