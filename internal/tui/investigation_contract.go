package tui

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

// investigationTarget is the ADR-021 1.1.0 operation input. Cluster is a
// facade-registered logical name obtained from the approved client binding.
type investigationTarget struct {
	Cluster   string `json:"cluster"`
	Namespace string `json:"namespace"`
	Workload  string `json:"workload"`
}

type investigationResponse struct {
	status       int
	invocationID string
	body         []byte
}

// This is the display projection of the contract. The facade verifies the
// underlying observations. The client checks that the result can be attributed
// to this invocation and that every displayed evidence reference resolves.
type investigationReport struct {
	investigationTarget
	InvocationID string    `json:"invocation_id"`
	GeneratedAt  time.Time `json:"generated_at"`
	Window       struct {
		Start time.Time `json:"start"`
		End   time.Time `json:"end"`
	} `json:"effective_time_range"`
	Summary  string                  `json:"summary"`
	Evidence []investigationEvidence `json:"evidence"`
	Causes   []investigationCause    `json:"probable_causes"`
}

type investigationEvidence struct {
	ID          string    `json:"id"`
	Type        string    `json:"type"`
	Source      string    `json:"source"`
	Status      string    `json:"status"`
	Reason      string    `json:"reason"`
	URI         string    `json:"uri"`
	CollectedAt time.Time `json:"collected_at"`
}

type investigationCause struct {
	Hypothesis    string   `json:"hypothesis"`
	Confidence    string   `json:"confidence"`
	Supporting    []string `json:"evidence_refs"`
	Contradicting []string `json:"contradicting_evidence_refs"`
	CounterStatus string   `json:"counter_evidence_status"`
}

const (
	abstentionPrefix         = "INSUFFICIENT_EVIDENCE:"
	maxInvestigationResponse = 1 << 20
)

func acceptInvestigation(response investigationResponse, target investigationTarget, started, received time.Time) (investigationReport, error) {
	invalid := errors.New("The diagnostics endpoint returned an invalid result.")
	if len(response.body) > maxInvestigationResponse || strings.TrimSpace(response.invocationID) == "" || len(response.invocationID) > 128 {
		return investigationReport{}, invalid
	}
	if response.status != http.StatusOK {
		return investigationReport{}, investigationFailure(response)
	}
	var report investigationReport
	if json.Unmarshal(response.body, &report) != nil ||
		report.InvocationID != response.invocationID || report.investigationTarget != target ||
		report.GeneratedAt.IsZero() || report.GeneratedAt.Before(started.Truncate(time.Second)) ||
		report.GeneratedAt.After(received.Add(5*time.Second)) ||
		report.Window.Start.IsZero() || report.Window.End.Before(report.Window.Start) ||
		strings.TrimSpace(report.Summary) == "" || !report.validEvidence() {
		return investigationReport{}, invalid
	}
	return report, nil
}

func investigationFailure(response investigationResponse) error {
	switch response.status {
	case http.StatusUnauthorized:
		return errors.New("Your diagnostics sign-in is unavailable or expired.")
	case http.StatusForbidden:
		var failure struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(response.body, &failure) == nil && failure.Code == "model_release_closed" {
			return errors.New("Model data release is closed for this workload.")
		}
		return errors.New("You are not authorized to investigate this workload.")
	default:
		return errors.New("The diagnostics endpoint could not complete this investigation.")
	}
}

func (r investigationReport) validEvidence() bool {
	if r.Evidence == nil || len(r.Evidence) > 500 || r.Causes == nil || len(r.Causes) > 20 ||
		(strings.HasPrefix(r.Summary, abstentionPrefix) && len(r.Causes) != 0) {
		return false
	}
	evidence := make(map[string]bool, len(r.Evidence))
	for _, item := range r.Evidence {
		if item.ID == "" || item.Type == "" || item.Source == "" || item.CollectedAt.IsZero() ||
			item.CollectedAt.After(r.GeneratedAt) || evidence[item.ID] {
			return false
		}
		switch item.Status {
		case "available":
			if item.URI == "" {
				return false
			}
		case "partial":
			if item.URI == "" || item.Reason == "" {
				return false
			}
		case "unavailable":
			if item.Reason == "" {
				return false
			}
		default:
			return false
		}
		evidence[item.ID] = true
	}
	for _, cause := range r.Causes {
		if strings.TrimSpace(cause.Hypothesis) == "" || len(cause.Supporting) == 0 ||
			cause.Contradicting == nil || len(cause.Supporting) > 50 || len(cause.Contradicting) > 50 {
			return false
		}
		switch cause.Confidence {
		case "low", "medium", "high":
		default:
			return false
		}
		if (cause.CounterStatus != "found" && cause.CounterStatus != "none_found") ||
			!knownEvidence(cause.Supporting, evidence) || !knownEvidence(cause.Contradicting, evidence) {
			return false
		}
	}
	return true
}

func knownEvidence(refs []string, evidence map[string]bool) bool {
	seen := make(map[string]bool, len(refs))
	for _, id := range refs {
		if !evidence[id] || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}
