# Accepted Run 4 baseline

The owner approved personal UX and multicluster acceptance for the Run 4 lineage ending at `a572d87050d2f899c5fde177a9a20dfcbc4941a8`. The branch `wp04/accepted-baseline` records the header-only removal of the `READ ONLY` label. The Kubernetes resource client retains the exact read-method, origin and route guard in `internal/kube/policy.go`, the existing authentication policy and native authorization. The accepted fleet configuration, discovery, metrics, resource explorer and signet carry forward.

Run 5 starts from this baseline on a dedicated branch. Its separate user-initiated forwarding capability follows the [approved proposal](04-PORT-FORWARDING-PROPOSAL.md). The acceptance runs for the baseline header change use loopback fixtures.
