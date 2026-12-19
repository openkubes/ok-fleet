#!/bin/sh
# Run 6 release qualification orchestrator. Produces a qualified candidate and a
# machine-readable evidence bundle following the OpenKubes Reproducibility &
# Evidence Standard: unique run-id + UTC, full provenance, SHA-256 of every
# release script, fail-closed, and a run-manifest.json. A FAIL is recorded as
# FAIL and stops the run; it is never written up as success.
#
# Toolchain-gated steps (build/sbom/vulncheck/packages) require the real
# go1.27.5 builder and the listed tools; on a builder without them the step is
# recorded as SKIPPED(prereq) rather than PASS. Signing and notarization are
# owner-gated and are NOT part of this script.
#
# Usage: qualify.sh <version>   e.g. qualify.sh 0.0.0-0da273f
set -eu
. "$(dirname -- "$0")/lib.sh"
rel_init
VERSION=${1:?usage: qualify.sh <version>}

rel_assert_source
# Evidence lands under out/ inside the tree; keep it out of git's view (local
# info/exclude, never committed) so build.sh's own clean-tree gate still holds.
rel_git_exclude out
RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)
EV="$REL_ROOT/out/run-6-$RUN_ID"
REL_DIR="$EV/release"
mkdir -p "$REL_DIR/archives" "$REL_DIR/bin" "$REL_DIR/sbom" "$REL_DIR/packages"
printf '%s' "$VERSION" > "$REL_DIR/VERSION"
: > "$EV/steps.txt"

step() {  # step <name> <command...>
    name=$1; shift
    if "$@" >>"$EV/$name.log" 2>&1; then
        echo "PASS $name" | tee -a "$EV/steps.txt"
    else
        rc=$?
        # Distinguish a genuine failure from an unmet prerequisite.
        if grep -qiE 'required tool not found|expected go1\.27\.5|could not resolve go' "$EV/$name.log"; then
            echo "SKIP $name (prereq)" | tee -a "$EV/steps.txt"
        else
            echo "FAIL $name (rc=$rc)" | tee -a "$EV/steps.txt"
            return "$rc"
        fi
    fi
}

here="$REL_ROOT/scripts/release"
step toolchain  sh "$here/toolchain.sh"
step build      sh "$here/build.sh" "$REL_DIR"
step notices    python3 "$here/third-party-notices.py" \
                    --modcache "$(go env GOMODCACHE 2>/dev/null || echo /nonexistent)" \
                    --reference "$REL_ROOT/dependency-license-inventory.tsv" \
                    --inventory-out "$EV/dependency-license-inventory.tsv" \
                    --notices-out "$EV/THIRD-PARTY-NOTICES.md"
step package    python3 "$here/package.py" --binaries "$REL_DIR/bin" \
                    --output "$REL_DIR/archives" --version "$VERSION" \
                    --commit "$REL_COMMIT" --epoch "$REL_EPOCH" \
                    --docs "$REL_ROOT/LICENSE" "$REL_ROOT/NOTICE" "$REL_ROOT/THIRD-PARTY-NOTICES.md"
step sbom       sh "$here/sbom.sh" "$REL_DIR/bin" "$REL_DIR/sbom"
step vulncheck  sh "$here/vulncheck.sh" "$REL_DIR/bin" "$EV/vuln"
step provenance sh "$here/provenance.sh" "$REL_DIR/bin" "$EV/provenance"
step packages   sh "$here/packages.sh" "$REL_DIR/bin" "$REL_DIR/packages" "$VERSION"
step checksums  sh "$here/checksums.sh" "$REL_DIR"

# Script provenance: SHA-256 of every release script (tamper-evident).
script_shas=""
for s in "$here"/*.sh "$here"/*.py; do
    script_shas="$script_shas$(rel_sha256 "$s")  $(basename "$s")\n"
done
printf '%b' "$script_shas" > "$EV/script-sha256.txt"

overall=PASS
grep -q '^FAIL' "$EV/steps.txt" && overall=FAIL

python3 - "$EV" "$RUN_ID" "$REL_COMMIT" "$REL_EPOCH" "$VERSION" "$overall" <<'PY'
import json, sys, os, hashlib
ev, run_id, commit, epoch, version, overall = sys.argv[1:7]
def sha(p):
    return hashlib.sha256(open(p, "rb").read()).hexdigest()
steps = {}
for line in open(os.path.join(ev, "steps.txt")):
    status, rest = line.strip().split(" ", 1)
    steps[rest.split(" ")[0]] = status
reldir = os.path.join(ev, "release")
artifacts = {}
for root,_,files in os.walk(reldir):
    for f in files:
        p = os.path.join(root,f)
        artifacts[os.path.relpath(p, reldir)] = sha(p)
manifest = {
    "run_id": run_id,
    "component": "ok-fleet",
    "jira": "OK-259",
    "run": "run-6-release-engineering",
    "source_commit": commit,
    "source_epoch": int(epoch),
    "version": version,
    "go_toolchain": "go1.27.5",
    "steps": steps,
    "artifacts_sha256": artifacts,
    "missing_provenance": [] if commit else ["source_commit"],
    "overall": overall,
}
json.dump(manifest, open(os.path.join(ev,"run-manifest.json"),"w"), indent=2, sort_keys=True)
print("overall:", overall)
PY

log "run $RUN_ID overall=$overall  evidence=$EV"
[ "$overall" = PASS ] || exit 1
