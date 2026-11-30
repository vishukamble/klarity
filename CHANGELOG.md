# Changelog

## Unreleased

### Added
- `RolloutRisk` category (Info): flags Deployments whose serving containers (ones that declare a `containerPort`) have no readiness probe. Kubernetes reports these rollouts as successful while new pods take traffic before the app can answer. Reuses the existing Deployment list, so there are no extra API calls. Not sent to Slack. Opt out with `settings.disable_rollout_risk: true`; filter with `--category rollout-risk`

## v1.2.0 — 2026-11-29

### Added
- **Read-only transport**: every client rejects non-GET requests client-side (`kube.ErrMutationBlocked`)
- **Per-cluster coverage**: auth failures, unreachable or TLS errors, timeouts and RBAC denials are classified and shown per cluster. A cluster that couldn't be read no longer shows "✅ No issues found"
- `GET /version` preflight stops a cluster's scan right away on expired credentials or an unreachable API server
- JSON output: `coverage` per cluster and `clusters_ok/partial/failed` in the summary
- Slack: "Incomplete coverage" section; sends even when there are 0 findings if any cluster wasn't fully scanned
- `klarity rbac`: prints the minimal get/list ClusterRole and binding (`--user`/`--group`/`--service-account`)
- `DeploymentRollout` category: progress deadline exceeded, `ReplicaFailure` (quota/admission blocking pod creation), zero ready replicas
- `settings.api_timeout_seconds` (default 30): per-request timeout
- `klarity uninstall` lists the files it will delete and asks to confirm (defaults to No); `--yes` skips the prompt; it refuses to run without a TTY unless `--yes` is given

### Fixed
- Deployments were listed in every namespace but never classified
- `$KUBECONFIG` with multiple paths was treated as a single file path
- go.mod: `k8s.io/api` and `k8s.io/apimachinery` pinned as direct deps; unused `golang.org/x/sync` marked indirect

## v1.0.4 — 2026-03-23

### Fixed
- `klarity init`: Single-cluster environments now auto-select without requiring manual space-toggle
- `klarity init`: Empty cluster selection now re-prompts instead of fatal exit

### Added
- Instant cache display — `klarity` shows last scan results immediately, refreshes in background
- Persistent scan log — every scan appended to `~/.klarity.log`
- `--history` flag — `klarity --history` shows last 10 scans, `--history 20` for more, `--history --env prod` to filter
- Classifier: Go structured log pattern `"command failed" err=[missing flags]` now produces clean one-line summary
- Hint when `kube-system` is excluded and control plane pods may be unhealthy

### Internal
- 260 tests passing
- `pkg/cache/` — new cache and log packages with full test coverage

## v1.0.3 — prior release

### Initial public release
- Multi-cluster scanning via kubeconfig contexts
- Environment auto-detection from cluster names
- CrashLoopBackOff, OOMKilled, ImagePullBackOff, Pending pod classification
- One-line log summarizer (Java, Python, Go, generic)
- Watch mode, JSON output, `--history` flag
- `klarity init` onboarding wizard
