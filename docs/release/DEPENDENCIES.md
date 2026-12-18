# Pseudo-version dependency investigation (F3)

**Decision: keep all five pinned pseudo-versions unchanged.** Pinning any of them
to the latest *tagged* release would be a **downgrade** (each pin sits above the
newest tag) and, for the indirect ones, would fight minimal-version selection
against the directly-required `charmbracelet/*` v2 and `k8s.io/*` v0.37.4 trees.
This satisfies the instruction to investigate "without introducing regressions
or unnecessary downgrades."

Evidence gathered with the frozen `go.mod`/`go.sum` and `go list -m -versions`
(module cache only, no source change):

| Module | Pinned | Latest stable tag | Direct? | Decision |
|---|---|---|---|---|
| `github.com/gorilla/websocket` | `v1.5.4-0.20250319132907-e064f32e3674` | `v1.5.3` | **direct** (go.mod line 11) | Keep. Commit is ahead of v1.5.3; required by the port-forward WebSocket-tunneling path. Downgrade to v1.5.3 would drop the needed commit. |
| `github.com/charmbracelet/ultraviolet` | `v0.0.0-20261204153200-39a299002c94` | *(no tags exist)* | indirect (bubbletea v2) | Keep. No tagged release exists to move to. |
| `github.com/rivo/uniseg` | `v0.4.8-0.20261110175422-3a370411ca06` | `v0.4.7` | indirect (charm stack) | Keep. Ahead of v0.4.7; selected by the TUI stack. |
| `github.com/modern-go/reflect2` | `v1.0.3-0.20250322232337-35a7c28c31ee` | `v1.0.2` | indirect (json-iterator → k8s) | Keep. Ahead of v1.0.2; k8s-tree selected. |
| `github.com/davecgh/go-spew` | `v1.1.2-0.20180830191138-d8f796af33cc` | `v1.1.1` | indirect (k8s tree) | Keep. Ahead of v1.1.1; the long-standing k8s-pinned commit. |

Integrity and auditability are already covered: every version is hash-pinned in
`go.sum`, embedded in the SBOM, and scanned by `govulncheck` (module, package,
source and binary modes) — the Run 5 scan reported zero findings and the Run 6
pipeline re-runs it against the **live** database at release time.

**Standing guard (added in Run 6):** the release pipeline keeps the frozen
`go.mod`/`go.sum` (`-mod=readonly`); any change to these pins is a reviewed code
change, never a side effect of release engineering. Re-evaluate a pin only when
its upstream cuts a stable release at or above the pinned commit **and** MVS
would select it — then it is a normal dependency bump with its own review, not a
downgrade.
