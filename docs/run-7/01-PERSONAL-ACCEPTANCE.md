# OK Fleet — Run 7 personal acceptance guide (live topology)

A short path to accept the Run 7 live multi-cluster topology view on your own
machine. Run 7 is **fixture-driven and read-only**: the topology screen replays
deterministic scenarios and contacts no cluster. Live acceptance against real
clusters is a separate, owner-gated phase (see §4).

Branch `run-7/live-topology` (off the frozen Run 6 baseline). CI already qualifies
every push: the "OK Fleet fixture verification" workflow runs `scripts/verify.sh`
(gofmt, `go mod verify`, `go vet`, `go test -race ./...`, build) on ubuntu-24.04
and macos-15 under the pinned go1.27.5.

## 1. Build (go1.27.5 builder)

```sh
git switch run-7/live-topology
go build -trimpath -o bin/ok2 ./cmd/fleet
```

Optional, to reproduce the CI gate locally:

```sh
sh scripts/verify.sh
```

## 2. Open the live topology

```sh
./bin/ok2          # against any kubeconfig; topology mode reads none of it
```

Press `:` to open the command palette, type `topology`, Enter. Keys in the view:

| Key | Action |
| --- | --- |
| `Space` | play / pause the animation |
| `]` / `[` | next / previous scenario |
| `→` (or `l`, `.`) | step one frame (pauses) |
| `c` | toggle colour / monochrome |
| `↑` / `↓` | scroll |
| `Esc` | back to the fleet dashboard |
| `q` | quit |

The view is rendered with bordered cards, side-by-side cluster columns that wrap
to your terminal width, state-coloured pod tiles, and adaptive light/dark. A
prominent **FIXTURE PLAYBACK** banner marks that no cluster is being observed.
Press `c` to switch to monochrome and confirm nothing depends on colour (state is
always carried by a glyph as well). Very narrow terminals fall back to a plain
monochrome-safe layout.

## 3. Accept each scenario (maps to the acceptance matrix)

Step through the six scenarios with `]`. For each, confirm the stated evidence.

1. **two-cluster-baseline** — two clusters shown independently; the same workload
   name appears in both with **distinct** node/pod tiles. No conflation.
2. **blue-green** — `r12` (blue) and `r13` (green) both present; on the second
   frame the observed Service selector and EndpointSlice membership move r12→r13,
   the active backend flips to r13, and the view states *traffic share not
   inferred*. Blue pods are retained (not failed).
3. **rolling-update** — the old ReplicaSet scales down while the new scales up;
   the revision ladder (r21 rolling out, r20 superseded, r19 scaled to zero) is
   correct; readiness tiles reflect surge/available.
4. **node-drain** — the cordoned node's pod terminates; replacements appear on
   other nodes with **new pod UIDs**; a capacity-blocked replacement shows as
   pending with its scheduler reason. No implication of live migration.
5. **stale-restricted** — a healthy cluster, a reconnecting/stale-metrics cluster,
   an RBAC-restricted cluster and a disconnected cluster are each labelled
   explicitly; stale meters show no percentage.
6. **timeline** — a coalesced Scheduled/Ready/EndpointChanged/Terminated/Pending/
   Stale stream with CPU/MEM over allocatable.

### Sign-off checklist

- [ ] Two-cluster fixture: independent node/pod state, duplicate names, no conflation.
- [ ] Rolling + blue-green: revisions, readiness and the endpoint switch correct.
- [ ] Drain: deleted vs replacement pod UIDs distinct; pending pods visible.
- [ ] Restricted/stale/disconnected and missing metrics explicit.
- [ ] Monochrome render carries all state via glyph + label.
- [ ] No cluster is contacted in topology mode (fixtures only); no writes anywhere.

## 4. What is explicitly NOT in this gate

- **No live cluster access.** The bounded-watch `LiveSource` is designed but not
  implemented; it needs a read-policy extension under ADR-Platform-000 and
  separate owner approval before any cluster I/O.
- **No merge, signing or publication.** Run 6 stays frozen and independently
  releasable; no release workflow, packaging, signing pipeline or `go.mod` pin
  was touched.

## 5. Hand back

On acceptance, the next decisions are yours: whether to open the `LiveSource`
ADR (bounded watches), whether to file the Run 7 story + subtasks under OK-259,
and when to fold `ok2 :topology` into the product README. None are done
autonomously.
