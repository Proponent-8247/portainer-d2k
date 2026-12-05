# D2K upstream compatibility audit — 2026-12-05

## Authority, scope and disposition

- Upstream target: `portainer/d2k@302cfa72d7c9f2500d4216f23e381b209a062d82`; tag **1.3.1** points to that exact commit (release published 2026-11-18T19:39:02Z).
- Shared original baseline: `2508dde0d06476029be6aaee999b01c8262b6cc0`.
- Recovered health branch: `67449ca0ec8e6c735744090896ac01b69809b36c`; frozen review source `96d3f9209ac48dacacb5dd8330e6d86129eb674c`.
- Fork develop: `1bf146afaf1eb3a989a8ca509ac5ddfd6d64210b`; compact network submission branch: `26a3ba20dda30ca514767c3a51682b28a3bdec99`.
- All comparisons use the shared merge base. Health branch 216 ahead/5 behind; fork develop 58 ahead/5 behind; compact network branch 1 ahead/5 behind. No open PRs on fork or upstream when queried.
- Upstream delta: **147 changed paths**; compare API reported +15,942/-1,552, but some late file-level statistics were zero/omitted, so do not treat that as a complete exact line count. Health delta: 43 paths, +8,409/-433 reported; network submission delta: 16 paths, +4,121/-401.
- Disposition: **retain and requalify the two feature intentions, not the obsolete implementation wholesale**. No merging/rebasing/release mutation. This is a targeted source/contract and compatibility audit of the changed upstream architecture, not a claim of complete independent line-by-line review of all 147 files.

## Upstream commits

| SHA | Change | Audit implication |
|---|---|---|
| 6901f1fb9df592e30ff0a5d4df24f0781fc066e1 | #24, API 1.52/mTLS/Portainer major refactor, Oct 27 | Native standalone health, run-once Pods, persistent networks, API contracts and security changes require semantic port |
| 1fc562ec7be77994108b0e6f564dfd0aed44f851 | 1.3.0 documentation, Oct 29 | Updated lifecycle and upgrade contracts |
| a3abc4bda0025ac6a8bee2ec656c6b570557ace3 | #26, security contexts, Nov 16 | Preserve default seccomp, capabilities and numeric user handling |
| fcd23998129f92a938f27f60f11cd7cc007bf9bd | #27, admission dry-run, Nov 17 | Preserve Docker errors and no partial resources on rejected create |
| 302cfa72d7c9f2500d4216f23e381b209a062d82 | #29, security migration retry, Nov 18 | Reapply translation after real API conflicts |

Sources: [full upstream compare](https://github.com/portainer/d2k/compare/2508dde0d06476029be6aaee999b01c8262b6cc0...302cfa72d7c9f2500d4216f23e381b209a062d82), [1.3.0 release](https://github.com/portainer/d2k/releases/tag/1.3.0), [1.3.1 release](https://github.com/portainer/d2k/releases/tag/1.3.1).

## Change inventory / overlap

Upstream paths: 48 internal/adapter, 18 internal/api, 6 internal/apispec, 11 internal/router, 29 test/e2e-related, plus 35 others (manifests, workflows, dependencies, configuration, PKI, server, filters, streams, errors and docs). The inventory is complete at path level, not every file's behavioral review.

Health and upstream both modify 21 paths:
`.github/workflows/ci.yml`, README, cmd/d2k.go, deploy/kubernetes.yaml, adapter/{adapter,container,events,exec,helpers,metrics,swarm,volume}.go, API/{containers,exec,images,networks,swarm,system} handlers, system_test.go, middleware, types.

Network and upstream both modify 12 paths:
README, deploy/kubernetes.yaml, adapter/{adapter,container,helpers,network,swarm}.go, API/{containers,networks}, config, router, types.

Overlap means both sides changed a file, not that a textual merge conflict was measured. A clean text merge would still be insufficient.

## Detailed source review

### Health and Docker/Compose semantics

Upstream `translate.go:455-500` maps explicit Docker HealthConfig to native exec ReadinessProbe. It warns on inherited image health and start interval; rounds to integer seconds; maps start period to InitialDelaySeconds. `state.go:173-238` derives health and failing streak from readiness and elapsed time, reverse-translates the probe, and selects first container status. `container.go:72,269,315-316,876,923,1224,1580` integrates native probe, admission and Service publish-not-ready behavior. Keep native simple health path; no need to make every standalone service depend on an always-running d2k exec monitor.

Docker semantics still differ: no exact probe history/output/logs or failing-streak accounting; a start period suppresses all probes rather than allowing early success to end grace; readiness may run faster while not Ready; a later failure inside the synthetic time window can be reported as starting after a prior success. Exact Docker timing remains a separately specified gap. Native readiness must not be silently substituted with liveness: Docker standalone unhealthy does not imply auto-restart, and upstream Services deliberately publish unready endpoints.

Upstream `pod.go:32-115`, `state.go:22-75,90-162` split container metadata Deployment from actual one-shot Pod for restart=no/on-failure; metadata Deployment can remain scaled to zero while the directly owned Pod runs. The old monitor's `health_manager.go:210-214` skips every zero-replica Deployment. Forward-porting it unmodified would miss these healthy/unhealthy one-shot containers. Preserve direct Deployment->Pod ownership and Deployment->ReplicaSet->Pod ownership separately, and select by actual target name/container generation rather than index. Upstream restart max attempts outside Swarm remain documented limitations.

### Swarm

Upstream `swarm.go:228-316,717-766`: its own Swarm spec does not include Healthcheck or restart Window, its Deployment has no health probe/readiness gate, and global mode falls back to one replica. Existing upstream native standalone health does **not** replace the Swarm health/task work. `SwarmListTasks:1260-1368` still sorts all matching pods by creation timestamp, uses max(status replicas, spec replicas), and supplies synthetic tasks; slot churn, equal timestamp instability, terminating status and old-service ownership remain relevant. These are not all new regressions; the original merge base already uses this broad model.

`SwarmUpdateService:1016-1096` changes image/env/replicas before update loop; after conflict, it fetches a fresh Deployment but does not reapply intent, allowing a successful no-op retry. Original baseline contains same bug (comment around line 997); classify inherited, not newly introduced by #24. Explicit replicas=0 during create is ignored by the positive-only check at line 339 (also inherited). SwarmCreateService's existing-service replacement at 785-805 preserves only Swarm service ID explicitly; a port must preserve required health/network lifecycle metadata or transactionally rederive it, reconcile services and avoid overwriting unrelated resources. Keep 002 unresolved; per-slot controllers are optional separate design, not a mandatory global migration.

### Networking

`network_record.go:20-117` persists one JSON record per network on the Namespace with resourceVersion JSON Patch and retry, plus a shared namespace-annotation ValidatingAdmissionPolicy. `network.go:36-137` records name/driver/labels/warnings, not enforceable internal/attachable metadata; explicitly says internal is not enforced and namespace network is flat. `network.go:283-313,448-476` separates attached and running endpoints; active endpoint check and namespace deletion are not atomic with container start/connect. `container.go:1710-1743` connects/disconnects only Deployment annotations, no membership admission or live endpoint policy. Porting old ConfigMap/in-memory network state as a second independent authority is unsafe; reuse namespace records or design explicit one-way migration with one authoritative source.

`container.go:1510-1601` has project DNS via headless Service, project labels, pod hostname/subdomain and DNS searches. Preserve this path and its ownerReferences; do not mistake project-scoped DNS lookup for an authorization boundary. Old network policy patch must include both one-shot and Deployment-managed Pods, stopped/restarted container lifecycle, membership mutations and service endpoint updates. Exclude d2k daemon and native unrelated workloads from network isolation. Preserve fail-closed handling, internal/shared networks, supported driver boundaries and Cilium as sole dataplane. The old network patch `network_isolation.go:243-367,448-479,610-655` persists separate ConfigMaps and changes template labels; direct copy would be incompatible with upstream store and one-shot Pod membership.

### Security, deployment, upgrade and CI

`go.mod` uses Go 1.26.11, moby/moby/api 1.52.0, zerolog 1.35.1; Kubernetes client 0.35.3 retained. Old branch depends on docker/docker and zap. Preserve the upstream API module and generated spec rather than reintroducing frozen module/advisories. Update imports and typed API structures, use upstream errdefs and contract tests.

`cmd/d2k.go:87-148`, `internal/server/server.go:52-127,153-196` implement signal-aware server, mTLS required unless insecure opt-in, optional unix socket, PKI, separate plain health port. Native server's /healthz is unconditional liveness; a future compatibility monitor must expose leadership/manager readiness and recover or fail closed when it loses the Lease, not leave API health green while its controller is dead. Do not bring back old unauthenticated service defaults. `deploy/kubernetes.yaml` uses non-root 65532, restricted container security context, separate admission policy, Docker host default; `deploy/admission-policy.yaml` limits the named d2k SA to its network annotations. Preserve installation-specific RoleBinding/ClusterRoleBinding names and admission policy lifecycle; test actual SA not cluster-admin. Namespace get/patch is intentionally in named namespace Role; Kubernetes apiserver v0.35.3 requestinfo.go:194-205 populates Namespace from named Namespace URL. Do **not** misclassify this as invalid just because Namespace object is cluster-scoped. Verify positive and negative actual authorization. Added custom status/Lease/ReplicaSet and NetworkPolicy operations will need scoped permissions; never grant cluster-admin to bypass failures.

`migrate.go:35-100,121-208` migrates old Docker names/labels/times and stopped security settings, deferring running objects to restart. 1.3.0 release explicitly warns first compose up after 1.2.x migration recreates every container, and data outside volumes may be lost. Plan PBS/PVC backup, dry-run inventory, compatibility and rollback. Preserve mTLS/CA, explicit swarm setting, storage and network semantics. Do not mutate Talos kit/release until validated. Native host bind mounts are deliberately unsupported in Compose host mode; use CSI/PVCs for remote media and explicit RO/RW mounts, not silent hostPath restoration.

Upstream CI [44244773223](https://github.com/portainer/d2k/actions/runs/44244773223) SUCCESS on 302cfa72: build, generated routes unchanged, vet, race, golangci-lint, govulncheck, tidy step, and registry multi-arch build/push success. Tidy step is warning-only on diff; retain strict check on fork. Upstream pre-release run 44381898411 SUCCESS. Existing upstream CI source has PR Buildx without explicit local context; prior branch #19 synthetic ref failure may recur, not verified on current PR. Keep local context as separate CI-only improvement, reproduce against normal PR before asserting broken. E2E corpus exists in test/e2e, but current observed CI does not prove all those lanes ran. Require real Portainer/Compose, Kind, Cilium/Talos and security-policy tests independently.

## Findings / applicability register

| ID | Severity | Category | Status / action |
|---|---|---|---|
| UP-001 | HIGH | Integration blocker | Health patch cannot blindly replace native healthProbe/containerState or reintroduce old API dependencies. Use upstream default native probe; design explicit precise compatibility path only for unrepresented semantics. |
| UP-002 | HIGH | Integration blocker | Old monitor skips zero-replica metadata Deployments, misses actual run-once Pods. Design correct direct/ReplicaSet ownership; test restart=no, on-failure, always, sidecars and recreated names. |
| UP-003 | HIGH | Remaining feature gap | Swarm health not in spec or Pod; stable slot lifecycle unresolved. Carry over invariants/tests and targeted 001/005/017 evidence; all requalify on 1.3.1. |
| UP-004 | HIGH | Integration blocker | Network storage and lifecycle changed; do not maintain two independent network records. One canonical store, explicit migration with no isolation widening, transactionally update live membership. |
| UP-005 | HIGH | Remaining security gap | Upstream internal/overlay network isolation explicitly not enforced; connect records membership only. Must add policy enforcement and test cross-network reachability before production. Not a hidden upstream security claim. |
| UP-006 | HIGH | Integration blocker | New mTLS, API spec, admission, security translation, RBAC and migration must not be regressed. Readiness must reflect compatibility-controller ownership. |
| UP-007 | MEDIUM | Inherited source defect | SwarmUpdateService conflict retry discards requested changes; baseline and new source both exhibit. Add red/green Kubernetes conflict test; preserve intended mutation on fresh object and fence UID. |
| UP-008 | MEDIUM | Inherited source defect | Explicit replicas=0 on Swarm create becomes 1; negative/overflow need validation; reproduce with API contract tests. |
| UP-009 | MEDIUM | Documented/native semantic limits | Probe start period, interval, inferred streak/history and first-container selection; characterize and test against Docker. No unconditional dual probing. |
| UP-010 | HIGH | Network integration risk | Active endpoint removal TOCTOU and malformed network records silently skipped; unsafe foundations for enforcement. Require fail-closed parsing plus transaction/reconciliation, actual direct-Pod membership and restart/delete/connect concurrency tests. |
| UP-011 | HIGH | Recovery test defect | Interrupted old branch HC-PRR-003 regression has gofmt error and nested fake-client operations inside reactor. client-go v0.35.3 testing/fake.go:134-153 locks across React; nested GET/UPDATE can deadlock. Fix fixture using object tracker directly, prove red then green on Lease UID+resourceVersion precondition, require real Lease takeover test. Existing focused/Kind selectors never ran new test. |
| UP-012 | HIGH | Upgrade risk | Upstream 1.2.x -> 1.3.x first Compose up recreates containers; network-policy migration and PVC/CA continuity not yet proven. Keep previous fork release usable until explicit migration/rollback test passes. |

These are source/contract findings and integration requirements, not live reproductions on upstream. Some overlap earlier HC-PRR findings; do not add them to original frozen 18 as if independent confirmed runtime regressions. Rejected lead: namespace-scoped Role on own named Namespace (special API request parsing); test authorization instead.

## Porting recommendation and acceptance matrix

1. Pin 1.3.1 source; preserve all published branches, prior review ledgers and old GHCR release. No wholesale historical merge. Use separately reviewed forward-port branches from exact upstream when implementation is authorized.
2. Native Docker-host compatibility first. Use native readiness for ordinary Compose; propose exact health semantics separately if demanded. For Swarm, preserve service/task invariants, stable logical slots, durable transaction/Lease fencing and correct health-gated endpoints; do not equate deterministic assignment with exact physical lineage.
3. Network isolation port first as independent feature using upstream persistent record API, upstream Compose DNS, real Pod membership and Kubernetes NetworkPolicy/Cilium. Use either compatible schema extension or explicit migration with one authority; preserve Docker API IDs and labels. Never claim security until deny/allow tests execute.
4. Reuse selected old regression tests, translated to new API. Complete 003/004/007/016 manager lifecycle, 009 ownership and remaining HC-PRR findings on whichever new architecture is chosen. Existing old closure results are historical, not 1.3.1 evidence.
5. Validate upstream normal PR CI, strict tidy/gofmt/build/test/vet/race/lint/govulncheck, generated API contracts and OCI amd64/arm64; include Compose spec/corpus, real-controller rollout/replacement, one-shot dependencies, hostile invalid metadata, lease interruption, namespace admission, Pod Security baseline/restricted, actual scoped service-account authorization, Cilium isolation and live native endpoints. Test both exact port branches independently then integrated Talos kit with no regressions.
6. Upgrade test: existing old fork metadata/ConfigMaps/Policies and PVCs, exported/retained TLS identity, compose recreation, explicit Swarm mode, migration refusal/rollback. No publish until validated exact SHA and accepted review.

## Audit checkpoint

Completed path-level comparison of 147 upstream paths, all five upstream commit titles/dates, 43 health and 16 network patch paths, overlap inventory, latest release/tag, high-risk implementation and manifest/CI paths noted above, and interrupted old-branch test/CI recovery. Remaining: independent exhaustive line-by-line audit of unrelated refactor surfaces (archive, filters, image, streams, API handlers etc.), baseline live reproduction, clean forward-port implementation and same-SHA acceptance. Product changes: **NONE — RO upstream audit**.

## Existing upstream E2E fixtures — reuse before inventing replacement tests

Reviewed `test/e2e/README.md`, `setup.sh`, `compose_spec.py`, `pod-security.sh`, `upgrade-1.2.sh`, plus `internal/adapter/{tls,admission}.go` at 302cfa72. These are real executable test paths, not evidence that this turn ran them.
- Compose spec cases around 98–107 assert native readiness translation and explicit start_interval warning; 159–163 check healthy and successful one-shot dependency ordering. Keep these when extending health, and extend tests to transient recovery, probe timing and failure-readback. The docs are generated from the CASES table: change fixtures and regenerate rather than editing the table alone.
- Compose networks around 264–277 and 344–345 assert warnings for unsupported aliases/internal network behavior today. Change expected behavior only for the explicitly enabled enforcement capability. Test legacy disabled behavior, real traffic denial and allow, concurrent connect/disconnect, direct Pod restarts and shared/external networks.
- Setup installs both modes with mTLS; Pod Security suite checks baseline and restricted, refusal on create/start and restoration of namespace labels. Preserve and expand these tests using a disposable cluster only.
- `upgrade-1.2.sh` exercises old 1.2.3 -> current host and Swarm modes, cert generation, migrated projects and retained volumes. Extend with the fork's existing network ConfigMaps/NetworkPolicies and previous TLS identity, with failed-migration rollback; do not claim vanilla upgrade tests cover fork-specific state.
- `internal/adapter/tls.go` contains a pending-client-secret recovery marker, and admission.go captures server-side dry-run warnings and converts forbidden errors. Preserve these rather than restoring older TLS startup or error translation.
- For long-running Compose workloads, choose explicit `restart: always` or `unless-stopped` when Deployment reconciliation/node rescheduling is required; use `no` for intentional one-shot tasks. Upstream's direct Pods do not receive Deployment-style rescheduling after node loss. Do not alter restart policy semantics implicitly.
- Namespace annotation storage is bounded by the API annotation size limit (upstream returns a Docker parameter error on non-conflict 422). Evaluate scale limits, schema compatibility and migration, rather than treating Namespace annotations as unbounded storage.
