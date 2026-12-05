# RECOVERY_JOURNAL — D2K upstream compatibility and health-check remediation

## Current recovery pointer
- Checkpoint: U5 (2026-12-05)
- Working branch: `feature/docker-healthchecks-upstream`
- Latest functional/test source AND fully validated old-baseline SHA: `e06f426cadcd9bdc9fcdc3abd270b93a0f01ccfe`
- Pre-checkpoint audit commit: `8eb7f3daa357f7691b76db06e98ddc5987c0ed9d` (documentation only)
- Frozen second review source: `96d3f9209ac48dacacb5dd8330e6d86129eb674c`
- Original upstream merge base: `2508dde0d06476029be6aaee999b01c8262b6cc0`
- Audited upstream SHA / 1.3.1: `302cfa72d7c9f2500d4216f23e381b209a062d82`
- Audits: `UPSTREAM-1.3.1-COMPATIBILITY-AUDIT.md` (UP-001–012); `WHOLE-BRANCH-UPSTREAM-AUDIT-2026-12-05.md` (BA-001–015, full branch/CI inventory and source-level findings)
- Ledger: 13 OPEN / 1 IN PROGRESS (002) / 4 FIXED (001, 003, 005, 017), old baseline only.
- Validation: focused 47573056682, six-case live Kind 47573056646, full Go/race and dual-arch OCI 47573056648 ALL PASS at exact functional SHA above; reverified U5.
- NEXT: verify durable audit and continue expanded source/test audit, starting upstream container/swarm/events/logs/translate and storage/API lifecycle, then deployment/release/security/corpus coverage. Resolve audit document factual errors if found. Verify registry digest and rulesets; independently reproduce new BA source hypotheses in isolated tests. Once audit complete, forward-port network first on 1.3.1 using compact 26a3ba20 protections, preserve fork-specific kit publishing separately; then native-first health/Swarm. No wholesale merge or release mutation. No runtime closure without exact-SHA live evidence.

## Journal protocol
This is the canonical current pointer and append-only chronological recovery log. Preserve historical checkpoints; only replace the single pointer above. Earlier R1–R6 entries remain intact in `HEALTHCHECK-RECOVERY-JOURNAL.md`. Findings are authoritative in `POST-REMEDIATION-REMEDIATION-HEALTHCHECK.md` and frozen review in `POST-REMEDIATION-REVIEW-HEALTHCHECK.md`. At each substantive checkpoint record pinned source/base, current branch SHA, validated SHA and exact CI results, coverage/findings, unresolved blockers and precise NEXT. Verify the committed journal from GitHub. Do not equate compile/unit green with positive/adversarial Kubernetes acceptance. Never rewrite published history or push unaccepted work into release branches.

## U1 — Recovery and audit baseline, 2026-12-05
- Prior conversation stopped after adding `internal/adapter/health_lease_fencing_test.go` at `67449ca0ec8e6c735744090896ac01b69809b36c`; no Lease-release source fix is present. Full run 38468019141 failed gofmt on that test and skipped tidy/build/test/vet/race; its OCI build passed. Focused 38468019104 and Kind 38468019232 passed, but neither selects the new Lease-release test. Do not call HC-PRR-003 reproduced or fixed.
- R6 exact source `c07df0765c3db85f729c9a20161ef20f2862730e`: focused 38467703307, full 38467703411 and Kind 38467703107 ALL SUCCESS. Kind logs explicitly show TestLiveCrashAfterPodDeleteBeforeIntentCommitRecoversSlot PASS (4.22s). Prior ledger still says pending; reconcile the original HC-PRR-005 scenario with this proof, distinguish manually injected crash boundary from full daemon process recovery.
- Old ledger: 14 OPEN, 2 IN PROGRESS, 2 FIXED (001/017). 002 remains unresolved; 005 verification recovered; 003 regression-only work started, red not yet executed.
- Upstream advanced five commits: 6901f1f (API 1.52/mTLS major refactor #24), 1fc562e (1.3.0 docs), a3abc4b (#26 security context translation), fcd2399 (#27 Pod Security admission errors), 302cfa7 (#29 retry security update on restart). 147 changed paths; compare summary reports 15,942 additions/1,552 deletions, with some per-file stats omitted/zero due to compare diff limits. Do not interpret those as exact complete line counts.
- Health branch 216 ahead / 5 behind upstream; fork develop 58 ahead / 5 behind; compact network PR branch 1 ahead / 5 behind; all share original merge base. No open fork PRs.
- Product changes: NONE — RO upstream compatibility audit. Documentation/journal changes only. Avoid continuing the obsolete health implementation before reviewing new upstream architecture.

## U2 — Upstream compatibility audit completed at targeted scope
- Audit document commit `32a03bca261b2e461f63a062aa561b2b3f6e31b2`: 147 changed path inventory, 5 upstream commits, 21 health-path and 12 network-path overlaps, source/contract analysis and UP-001–012 applicability findings. This is not exhaustive line-by-line review of every unrelated changed file. Upstream 1.3.1 exact-tag 302cfa72 CI 44244773223 and pre-release 44381898411 succeeded; the PR Buildx path and live corpus gates remain unqualified.
- Key decision: preserve upstream Docker API 1.52, moby module, zerolog, mTLS, admission, Pod Security and direct-Pod lifecycle; native readiness probes for normal Compose, separately decide precise semantics and Swarm health. Network-isolation feature remains needed, but reconcile to one persistent network-record authority and actual direct/ReplicaSet Pod membership. Do not silently restore old insecure defaults, hostPath behavior, or deployment-only controller assumptions.
- Rejected namespace Role false lead: named Namespace requests populate Namespace in Kubernetes request parser. Actual scoped authorization still required.
- Ledger reconciliation commit `54a2249cfa90c4d6a0c2a9e97cecdc0193a34f42`: HC-PRR-005 fixed for old reported slot-poisoning defect with 38467703307 / 38467703107 / 38467703411 exact c07df0765c evidence. HC-PRR-003 in progress, red not yet executed, fixture deadlock risk independently confirmed against client-go v0.35.3 Fake.Invokes lock. Original frozen 18 findings remain intact; all old fixed claims require 1.3.1 requalification.
- Product changes: NONE during RO audit. Separate next activity is a narrow old-baseline HC-PRR-003 repair, to preserve transferable safety invariant without altering release branches or claiming new upstream validation.

## U3 — Resumed HC-PRR-003, isolated old-baseline safety repair
- Corrected fixture deadlock and formatting + selected red test in `72b68cc8fd62bf2c543c87d70d6c6a071a7c125a`. Reactor now uses object tracker rather than recursive fake client invocation.
- **RED** focused [47572905278](https://github.com/Proponent-8247/portainer-d2k/actions/runs/47572905278): TestHealthManagerLeaseReleaseCannotDeleteSuccessor failed (missing UID/RV preconditions and successor Lease deleted); other selected tests passed. This is behavioral red evidence, not just a compile failure.
- Real Kubernetes API interleaving/positive release test in `d2086723820a348dd568bdb0fa7b9d1a180e0b6b`: HTTP transport hook updates holder and ResourceVersion between ownership GET and DELETE, then verifies new holder survives and can release normally. Real pre-fix Kind 47573021000 pending.
- Product fix `e06f426cadcd9bdc9fcdc3abd270b93a0f01ccfe`: releaseHealthManagerLease uses the observed native Lease UID AND ResourceVersion delete preconditions. Conflict must not be retried as unconditional deletion. This is a narrow old-baseline continuation, not a merge or forward-port.
- Exact-source validation started: focused 47573056682, Kind 47573056646, full 47573056648. Pending at this checkpoint, no acceptance assumed. Health and network forward-port to 1.3.1 still not implemented.

## U4 — Exact-source acceptance and recovery closure
- Real pre-fix Kind 47573021000 reproduced successor Lease deletion in TestLiveLeaseHandoffPreservesSuccessor (404 on successor GET), not just fixture/format failure. The five pre-existing live cases passed.
- Exact post-fix e06f426cadcd9bdc9fcdc3abd270b93a0f01ccfe focused 47573056682 PASS (11 selected regressions and format); Kind 47573056646 PASS (all six cases, including adversarial takeover and legitimate Lease release). Full 47573056648 completed SUCCESS in both jobs: formatting, strict tidy, build, unit/integration, vet, race, amd64/arm64 OCI.
- Closure committed to remediation ledger at 76e6b61a3e650840cf33dc34aa480befde025da4. HC-PRR-003 is FIXED on old baseline only. Frozen 18 findings remain preserved. HC-PRR-002 IN PROGRESS; 13 OPEN; 4 FIXED. Audit addendum 2c8387583e6468f1db3b8779934443648e381aa3 covers reuse of upstream test/e2e corpus and migration/security acceptance.
- No upstream forward-port, branch synchronization, release mutation, or upstream PR submission performed. Upstream 1.3.1 native CI success is not qualification of our features. Targeted changed-path inventory and high-risk contract/source audit completed, not exhaustive line-by-line review of all 147 paths.
- Recovery journal and ledger are append-only in history, with one replaceable pointer. Next stage must retain upstream 1.3.1 improvements rather than transplant old feature implementation wholesale.

## U5 — Whole-branch reconciliation and expanded upstream review
- Recovered U4; independently enumerated all 14 fork and 3 upstream branches, exact tips, both-direction ancestry, recursive file tree equality for duplicate/snapshot refs, and current release/PR state. All 14 fork branches remain five behind 1.3.1; health and network diverge at 2508dde0. Two network submission refs are identical file trees; compact 26a3ba20 retains safety checks absent from develop. Five CI base refs identical and three historical validation refs workflow-only differences.
- Audit document committed at 8eb7f3daa357f7691b76db06e98ddc5987c0ed9d. BA-001–015 source/contract findings, no new live reproductions. Exact-head CI rechecked, including develop GHCR publish success and legacy publisher credential failures, compact network PR green Go/OCI but no Cilium evidence, health functional SHA green and docs-only subsequent delta. Original HC ledger unchanged.
- Product changes NONE; no release, merge, branch deletion or submission. Full branch inventory completed, not exhaustive code audit or new runtime qualification. Continue from NEXT above. Preserve all historical evidence and requalify against current upstream.
