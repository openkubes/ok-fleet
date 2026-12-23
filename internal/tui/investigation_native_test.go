package tui

import (
	"testing"

	"github.com/openkubes/ok-fleet/internal/fleet"
	"github.com/openkubes/ok-fleet/internal/resource"
)

func TestNativeDiagnosticsBindsConfiguredFleetSourceAndObjectUID(t *testing.T) {
	target := nativeDiagnosticsTarget{
		Source: "/lab/a.yaml", Context: "same-context", UID: "deployment-on-a",
		Cluster: "lab-a", Namespace: "synthetic", Workload: "same-name",
	}
	identity := nativeDiagnosticsIdentity{profile: nativeDiagnosticsProfile{
		Subject: "approved-subject", Targets: []nativeDiagnosticsTarget{target},
	}}
	selected := investigationSelection{
		fleet: fleet.ID{Source: target.Source, Context: target.Context}, kind: resource.Deployments,
		key: resource.Key{UID: target.UID, Namespace: target.Namespace, Name: target.Workload},
	}
	if _, ok := identity.bind(selected); ok {
		t.Fatal("bound a target before native sign-in")
	}
	identity.sub, identity.session = "approved-subject", "approved-session"
	if binding, ok := identity.bind(selected); !ok || binding.target.Cluster != "lab-a" || binding.session != "approved-session" {
		t.Fatal("did not bind the exact signed-in target")
	}
	other := selected
	other.fleet.Source = "/lab/b.yaml"
	if _, ok := identity.bind(other); ok {
		t.Fatal("bound a same-named workload from another source")
	}
	other = selected
	other.key.UID = "replacement-on-a"
	if _, ok := identity.bind(other); ok {
		t.Fatal("bound a replacement Deployment")
	}
}
