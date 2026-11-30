package kube

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"sort"
	"strings"
	"sync"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/client-go/kubernetes"
)

// ── Resource names ────────────────────────────────────────────────────────────

// Resource identifiers used when recording access problems. They are the
// Kubernetes resource names so they map 1:1 onto RBAC rules (see
// RequiredPermissions).
const (
	ResNamespaces   = "namespaces"
	ResNodes        = "nodes"
	ResPods         = "pods"
	ResPodLogs      = "pods/log"
	ResDeployments  = "deployments"
	ResHPAs         = "horizontalpodautoscalers"
	ResServices     = "services"
	ResEndpoints    = "endpoints"
	ResEvents       = "events"
	ResQuotas       = "resourcequotas"
	ResPVCs         = "persistentvolumeclaims"
	ResDaemonSets   = "daemonsets"
	ResStatefulSets = "statefulsets"
	ResJobs         = "jobs"
	ResCronJobs     = "cronjobs"
)

// Permission is one RBAC rule klarity needs. Verbs are always read-only.
type Permission struct {
	APIGroup  string
	Resources []string
	Verbs     []string
}

// RequiredPermissions is the complete, minimal set of RBAC permissions the
// scanners use. It is the single source of truth for `klarity rbac`.
// Only get/list — klarity never needs watch, create, update, patch or delete.
var RequiredPermissions = []Permission{
	{APIGroup: "", Resources: []string{ResNamespaces, ResNodes, ResPods, ResServices, ResEvents, ResQuotas, ResPVCs}, Verbs: []string{"list"}},
	{APIGroup: "", Resources: []string{ResEndpoints, ResPodLogs}, Verbs: []string{"get"}},
	{APIGroup: "apps", Resources: []string{ResDeployments, ResDaemonSets, ResStatefulSets}, Verbs: []string{"list"}},
	{APIGroup: "autoscaling", Resources: []string{ResHPAs}, Verbs: []string{"list"}},
	{APIGroup: "batch", Resources: []string{ResJobs, ResCronJobs}, Verbs: []string{"list"}},
}

// ── Error classification ──────────────────────────────────────────────────────

// ErrorKind is the root-cause class of a failed API call.
type ErrorKind string

const (
	ErrKindAuth        ErrorKind = "auth"        // 401 / credential plugin failed / token expired
	ErrKindForbidden   ErrorKind = "forbidden"   // 403 — authenticated but RBAC denies
	ErrKindUnreachable ErrorKind = "unreachable" // DNS, connection refused, VPN down
	ErrKindTLS         ErrorKind = "tls"         // certificate not trusted / mismatched
	ErrKindTimeout     ErrorKind = "timeout"     // deadline exceeded, server timeout
	ErrKindNotServed   ErrorKind = "not_served"  // 404 on a list — API not installed on this cluster
	ErrKindOther       ErrorKind = "other"
)

// ClassifyError maps an API error to an ErrorKind. Returns "" for nil.
func ClassifyError(err error) ErrorKind {
	if err == nil {
		return ""
	}
	switch {
	case apierrors.IsUnauthorized(err):
		return ErrKindAuth
	case apierrors.IsForbidden(err):
		return ErrKindForbidden
	case apierrors.IsNotFound(err):
		return ErrKindNotServed
	case apierrors.IsTimeout(err), apierrors.IsServerTimeout(err),
		errors.Is(err, context.DeadlineExceeded):
		return ErrKindTimeout
	}

	var unknownAuth x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var certErr x509.CertificateInvalidError
	if errors.As(err, &unknownAuth) || errors.As(err, &hostErr) || errors.As(err, &certErr) {
		return ErrKindTLS
	}

	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ErrKindTimeout
	}
	var dnsErr *net.DNSError
	var opErr *net.OpError
	if errors.As(err, &dnsErr) || errors.As(err, &opErr) {
		return ErrKindUnreachable
	}

	// Fallback on message text: exec credential plugins and wrapped transport
	// errors frequently lose their concrete types.
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "getting credentials"),
		strings.Contains(msg, "exec plugin"),
		strings.Contains(msg, "unauthorized"),
		strings.Contains(msg, "token has expired"),
		strings.Contains(msg, "refresh token"):
		return ErrKindAuth
	case strings.Contains(msg, "x509:"), strings.Contains(msg, "tls:"):
		return ErrKindTLS
	case strings.Contains(msg, "i/o timeout"),
		strings.Contains(msg, "deadline exceeded"),
		strings.Contains(msg, "client.timeout"):
		return ErrKindTimeout
	case strings.Contains(msg, "connection refused"),
		strings.Contains(msg, "no such host"),
		strings.Contains(msg, "no route to host"),
		strings.Contains(msg, "network is unreachable"):
		return ErrKindUnreachable
	}
	return ErrKindOther
}

// IsClusterFatal reports whether an error of this kind means nothing else on
// the cluster will succeed either (so scanning should stop immediately).
func IsClusterFatal(k ErrorKind) bool {
	switch k {
	case ErrKindAuth, ErrKindUnreachable, ErrKindTLS, ErrKindTimeout:
		return true
	}
	return false
}

// ── Preflight ─────────────────────────────────────────────────────────────────

// Preflight makes one cheap read (GET /version) to detect unreachable clusters
// and rejected credentials before fanning out ~12 calls per namespace.
// Returns nil when the cluster should be scanned. A 403 on /version is not
// fatal — some hardened clusters hide it from non-admins.
func Preflight(cs kubernetes.Interface) error {
	_, err := cs.Discovery().ServerVersion()
	if err == nil || ClassifyError(err) == ErrKindForbidden {
		return nil
	}
	return err
}

// ── Per-cluster access report ─────────────────────────────────────────────────

// AccessStatus summarises how much of a cluster was actually scanned.
type AccessStatus string

const (
	AccessOK      AccessStatus = "ok"      // every call succeeded
	AccessPartial AccessStatus = "partial" // some resources/namespaces could not be read
	AccessFailed  AccessStatus = "failed"  // the cluster could not be scanned at all
)

// AccessProblem is one distinct non-RBAC failure (deduplicated by kind+resource).
type AccessProblem struct {
	Kind     ErrorKind `json:"kind"`
	Resource string    `json:"resource,omitempty"`
	Message  string    `json:"message"`
	Count    int       `json:"count"`
}

// ClusterAccess records what klarity could and could not read on one cluster.
// It is structured data only; pkg/output decides how to display it.
type ClusterAccess struct {
	EnvName           string `json:"env"`
	ClusterCtx        string `json:"context"`
	NamespacesScanned int    `json:"namespaces_scanned"`

	// Fatal is set when the cluster could not be scanned at all.
	Fatal *AccessProblem `json:"fatal,omitempty"`

	// Denied maps resource → namespaces where RBAC returned 403.
	// Cluster-scoped resources (nodes) use the namespace "".
	Denied map[string][]string `json:"denied,omitempty"`

	// Problems are other per-call failures (timeouts, not-served APIs, ...).
	Problems []AccessProblem `json:"problems,omitempty"`
}

// Status derives the overall coverage status.
func (a ClusterAccess) Status() AccessStatus {
	if a.Fatal != nil {
		return AccessFailed
	}
	if len(a.Denied) > 0 || len(a.Problems) > 0 {
		return AccessPartial
	}
	return AccessOK
}

// DeniedResources returns the denied resource names, sorted.
func (a ClusterAccess) DeniedResources() []string {
	out := make([]string, 0, len(a.Denied))
	for r := range a.Denied {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

// AccessRecorder collects access results for one cluster. Safe for concurrent
// use by the per-namespace goroutines.
type AccessRecorder struct {
	mu     sync.Mutex
	access ClusterAccess
	seen   map[string]int // kind|resource → index into Problems
}

// NewAccessRecorder starts a report for env/cluster.
func NewAccessRecorder(envName, clusterCtx string) *AccessRecorder {
	return &AccessRecorder{
		access: ClusterAccess{EnvName: envName, ClusterCtx: clusterCtx},
		seen:   make(map[string]int),
	}
}

// Record notes the outcome of one API call. nil errors are ignored.
// namespace is "" for cluster-scoped resources.
func (r *AccessRecorder) Record(resource, namespace string, err error) {
	kind := ClassifyError(err)
	if kind == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if kind == ErrKindForbidden {
		if r.access.Denied == nil {
			r.access.Denied = make(map[string][]string)
		}
		r.access.Denied[resource] = append(r.access.Denied[resource], namespace)
		return
	}

	key := string(kind) + "|" + resource
	if i, ok := r.seen[key]; ok {
		r.access.Problems[i].Count++
		return
	}
	r.seen[key] = len(r.access.Problems)
	r.access.Problems = append(r.access.Problems, AccessProblem{
		Kind: kind, Resource: resource, Message: err.Error(), Count: 1,
	})
}

// Fail marks the whole cluster as unscannable.
func (r *AccessRecorder) Fail(resource string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.access.Fatal = &AccessProblem{
		Kind: ClassifyError(err), Resource: resource, Message: err.Error(), Count: 1,
	}
}

// SetNamespacesScanned records how many namespaces were in scope.
func (r *AccessRecorder) SetNamespacesScanned(n int) {
	r.mu.Lock()
	r.access.NamespacesScanned = n
	r.mu.Unlock()
}

// Report returns a snapshot with namespace lists sorted for stable output.
func (r *AccessRecorder) Report() ClusterAccess {
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.access
	if len(a.Denied) > 0 {
		cp := make(map[string][]string, len(a.Denied))
		for k, v := range a.Denied {
			ns := append([]string(nil), v...)
			sort.Strings(ns)
			cp[k] = ns
		}
		a.Denied = cp
	}
	a.Problems = append([]AccessProblem(nil), a.Problems...)
	return a
}
