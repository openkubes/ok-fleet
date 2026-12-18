package fleet

import (
	"slices"
	"sort"
	"strings"
)

// Search ranks whole tokens before substrings and subsequences. Ties use the
// exact context and source, so duplicate names remain distinct and stable.
func (r *Registry) Search(query string) []Entry {
	tokens := strings.Fields(strings.ToLower(query))
	type match struct {
		entry Entry
		score int
	}
	var matches []match
	for _, e := range r.entries {
		fields := []string{e.ID.Context, e.ID.Source, e.Cluster, e.FleetName}
		fields = append(fields, e.Aliases...)
		score := 0
		for _, token := range tokens {
			best := 0
			for _, field := range fields {
				best = max(best, relevance(strings.ToLower(field), token))
			}
			if best == 0 {
				score = -1
				break
			}
			score += best
		}
		if score >= 0 {
			matches = append(matches, match{e, score})
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := matches[i], matches[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if a.entry.ID.Context != b.entry.ID.Context {
			return a.entry.ID.Context < b.entry.ID.Context
		}
		return a.entry.ID.Source < b.entry.ID.Source
	})
	entries := make([]Entry, 0, len(matches))
	for _, m := range matches {
		e := m.entry
		e.Aliases = slices.Clone(e.Aliases)
		entries = append(entries, e)
	}
	return entries
}

func relevance(text, query string) int {
	switch {
	case text == query:
		return 4
	case strings.HasPrefix(text, query):
		return 3
	case strings.Contains(text, query):
		return 2
	}
	need := []rune(query)
	for _, c := range text {
		if c == need[0] {
			need = need[1:]
			if len(need) == 0 {
				return 1
			}
		}
	}
	return 0
}
