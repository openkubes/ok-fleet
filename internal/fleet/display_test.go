package fleet

import "testing"

func TestDisplayNameResolutionKeepsCanonicalIdentity(t *testing.T) {
	base := Entry{ID: ID{Source: "/home/operator/.kube/ok-infra.yaml", Context: "default"},
		Cluster: "default", Server: "https://api.fixture.invalid:6443/prefix"}
	for _, tc := range []struct {
		name, cluster, context, path, alias, want string
	}{
		{name: "source for generic names", cluster: "default", context: "default", path: base.ID.Source, want: "ok-infra"},
		{name: "cluster label", cluster: "customer-lab", context: "engineer", path: base.ID.Source, want: "customer-lab"},
		{name: "context fallback", cluster: "kubernetes", context: "engineering", path: base.ID.Source, want: "engineering"},
		{name: "owner alias", cluster: "default", context: "default", path: base.ID.Source, alias: "Lab West", want: "Lab West"},
		{name: "origin fallback", cluster: "default", context: "default", path: "/home/operator/.kube/config", want: "api.fixture.invalid:6443"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := base
			e.ID, e.Cluster = ID{Source: tc.path, Context: tc.context}, tc.cluster
			e.Aliases = []string{tc.alias}
			id := e.ID
			if got := e.DisplayName(); got != tc.want || e.ID != id {
				t.Fatalf("display = %q; identity = %+v", got, e.ID)
			}
		})
	}
}
