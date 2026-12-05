# RECOVERY_JOURNAL — D2K upstream compatibility and health-check remediation

## Current recovery pointer
- Checkpoint: U1 (2026-12-05)
- Working branch: `feature/docker-healthchecks-upstream`
- Recovered HEAD before this journal: `67449ca0ec8e6c735744090896ac01b69809b36c`
- Frozen second review source: `96d3f9209ac48dacacb5dd8330e6d86129eb674c`
- Original upstream merge base: `2508dde0d06476029be6aaee999b01c8262b6cc0`
- Current upstream audited SHA: `302cfa72d7c9f2500d4216f23e381b209a062d82`
- Last fully validated functional source on old baseline: `c07df0765c3db85f729c9a20161ef20f2862730e`
- NEXT: finish targeted upstream source/contract audit, reconcile HC-PRR ledger and record upstream porting blockers. Do not rebase or alter release branches.

## Journal protocol
This is the canonical current pointer and append-only chronological recovery log. Preserve historical checkpoints; only replace the single pointer above. Earlier R1–R6 entries remain intact in `HEALTHCHECK-RECOVERY-JOURNAL.md`. Findings are authoritative in `POST-REMEDIATION-REMEDIATION-HEALTHCHECK.md` and frozen review in `POST-REMEDIATION-REVIEW-HEALTHCHECK.md`. At each substantive checkpoint record pinned source/base, current branch SHA, validated SHA and exact CI results, coverage/findings, unresolved blockers and precise NEXT. Verify the committed journal from GitHub. Do not equate compile/unit green with positive/adversarial Kubernetes acceptance. Never rewrite published history or push unaccepted work into release branches.

## U1 — Recovery and audit baseline, 2026-12-05
- Prior conversation stopped after adding `internal/adapter/health_lease_fencing_test.go` at `67449ca0ec8e6c735744090896ac01b69809b36c`; no Lease-release source fix is present. Full run 38468019141 failed gofmt on that test and skipped tidy/build/test/vet/race; its OCI build passed. Focused 38468019104 and Kind 38468019232 passed, but neither selects the new Lease-release test. Do not call HC-PRR-003 reproduced or fixed.
- R6 exact source `c07df0765c3db85f729c9a20161ef20f2862730e`: focused 38467703307, full 38467703411 and Kind 38467703107 ALL SUCCESS. Kind logs explicitly show TestLiveCrashAfterPodDeleteBeforeIntentCommitRecoversSlot PASS (4.22s). Prior ledger still says pending; reconcile the original HC-PRR-005 scenario with this proof, distinguish manually injected crash boundary from full daemon process recovery.
- Old ledger: 14 OPEN, 2 IN PROGRESS, 2 FIXED (001/017). 002 remains unresolved; 005 verification recovered; 003 regression-only work started, red not yet executed.
- Upstream advanced five commits: 6901f1f (API 1.52/mTLS major refactor #24), 1fc562e (1.3.0 docs), a3abc4b (#26 security context translation), fcd2399 (#27 Pod Security admission errors), 302cfa7 (#29 retry security update on restart). 147 changed paths; compare summary reports 15,942 additions/1,552 deletions, with some per-file stats omitted/zero due to compare diff limits. Do not interpret those as exact complete line counts.
- Health branch 216 ahead / 5 behind upstream; fork develop 58 ahead / 5 behind; compact network PR branch 1 ahead / 5 behind; all share original merge base. No open fork PRs.
- Product changes: NONE — RO upstream compatibility audit. Documentation/journal changes only. Avoid continuing the obsolete health implementation before reviewing new upstream architecture.
