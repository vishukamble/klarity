package kube

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"reflect"
	"sync"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

var podsGR = schema.GroupResource{Resource: "pods"}

func TestClassifyError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want ErrorKind
	}{
		{"nil", nil, ""},
		{"401", apierrors.NewUnauthorized("bad token"), ErrKindAuth},
		{"403", apierrors.NewForbidden(podsGR, "", errors.New("rbac")), ErrKindForbidden},
		{"403 wrapped", fmt.Errorf("listing pods in %q: %w", "ns", apierrors.NewForbidden(podsGR, "", errors.New("x"))), ErrKindForbidden},
		{"404 not served", apierrors.NewNotFound(podsGR, ""), ErrKindNotServed},
		{"server timeout", apierrors.NewServerTimeout(podsGR, "list", 1), ErrKindTimeout},
		{"ctx deadline", fmt.Errorf("x: %w", context.DeadlineExceeded), ErrKindTimeout},
		{"dns", &net.DNSError{Err: "no such host", Name: "api.example"}, ErrKindUnreachable},
		{"op error refused", &net.OpError{Op: "dial", Err: errors.New("connection refused")}, ErrKindUnreachable},
		{"x509 unknown authority", fmt.Errorf("Get: %w", x509.UnknownAuthorityError{}), ErrKindTLS},
		{"exec plugin text", errors.New(`getting credentials: exec: executable kubelogin not found`), ErrKindAuth},
		{"expired token text", errors.New("oidc: token has expired"), ErrKindAuth},
		{"tls text", errors.New("tls: failed to verify certificate: x509: certificate signed by unknown authority"), ErrKindTLS},
		{"refused text", errors.New("dial tcp 10.0.0.1:443: connect: connection refused"), ErrKindUnreachable},
		{"io timeout text", errors.New("dial tcp 10.0.0.1:443: i/o timeout"), ErrKindTimeout},
		{"client timeout text", errors.New("net/http: request canceled (Client.Timeout exceeded while awaiting headers)"), ErrKindTimeout},
		{"other", errors.New("something odd"), ErrKindOther},
		{"conflict is other", apierrors.NewConflict(podsGR, "x", errors.New("c")), ErrKindOther},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ClassifyError(tt.err); got != tt.want {
				t.Errorf("ClassifyError(%v) = %q, want %q", tt.err, got, tt.want)
			}
		})
	}
}

func TestIsClusterFatal(t *testing.T) {
	for k, want := range map[ErrorKind]bool{
		ErrKindAuth: true, ErrKindUnreachable: true, ErrKindTLS: true, ErrKindTimeout: true,
		ErrKindForbidden: false, ErrKindNotServed: false, ErrKindOther: false,
	} {
		if got := IsClusterFatal(k); got != want {
			t.Errorf("IsClusterFatal(%q) = %v, want %v", k, got, want)
		}
	}
}

func TestAccessRecorder_StatusAndAggregation(t *testing.T) {
	r := NewAccessRecorder("prod", "ctx")
	if s := r.Report().Status(); s != AccessOK {
		t.Fatalf("empty recorder status = %q, want ok", s)
	}

	r.Record(ResPods, "a", nil) // nil is ignored
	forbidden := apierrors.NewForbidden(schema.GroupResource{Group: "batch", Resource: "cronjobs"}, "", errors.New("x"))
	r.Record(ResCronJobs, "b", forbidden)
	r.Record(ResCronJobs, "a", forbidden)
	r.Record(ResNodes, "", apierrors.NewForbidden(schema.GroupResource{Resource: "nodes"}, "", errors.New("x")))
	notServed := apierrors.NewNotFound(schema.GroupResource{Group: "autoscaling", Resource: "horizontalpodautoscalers"}, "")
	r.Record(ResHPAs, "a", notServed)
	r.Record(ResHPAs, "b", notServed)

	rep := r.Report()
	if rep.Status() != AccessPartial {
		t.Fatalf("status = %q, want partial", rep.Status())
	}
	if got := rep.Denied[ResCronJobs]; !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("Denied[cronjobs] = %v, want sorted [a b]", got)
	}
	if got := rep.DeniedResources(); !reflect.DeepEqual(got, []string{ResCronJobs, ResNodes}) {
		t.Errorf("DeniedResources = %v", got)
	}
	if len(rep.Problems) != 1 || rep.Problems[0].Kind != ErrKindNotServed || rep.Problems[0].Count != 2 {
		t.Errorf("Problems = %+v, want one not_served ×2", rep.Problems)
	}

	r.Fail("server", apierrors.NewUnauthorized("expired"))
	rep = r.Report()
	if rep.Status() != AccessFailed || rep.Fatal.Kind != ErrKindAuth {
		t.Errorf("after Fail: status=%q fatal=%+v", rep.Status(), rep.Fatal)
	}
}

func TestAccessRecorder_Concurrent(t *testing.T) {
	r := NewAccessRecorder("e", "c")
	err := apierrors.NewForbidden(podsGR, "", errors.New("x"))
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r.Record(ResPods, fmt.Sprintf("ns-%02d", i), err)
			r.Record(ResJobs, "x", errors.New("boom"))
		}(i)
	}
	wg.Wait()
	rep := r.Report()
	if len(rep.Denied[ResPods]) != 50 {
		t.Errorf("denied pods = %d, want 50", len(rep.Denied[ResPods]))
	}
	if len(rep.Problems) != 1 || rep.Problems[0].Count != 50 {
		t.Errorf("problems = %+v, want 1 deduped ×50", rep.Problems)
	}
}

func TestAccessRecorder_ReportIsSnapshot(t *testing.T) {
	r := NewAccessRecorder("e", "c")
	r.Record(ResPods, "b", apierrors.NewForbidden(podsGR, "", errors.New("x")))
	rep := r.Report()
	rep.Denied[ResPods][0] = "mutated"
	if r.Report().Denied[ResPods][0] != "b" {
		t.Error("Report() leaked internal state")
	}
}

func TestPreflight(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		wantErr bool
	}{
		{"ok", nil, false},
		{"unauthorized is fatal", apierrors.NewUnauthorized("expired"), true},
		{"forbidden is tolerated", apierrors.NewForbidden(schema.GroupResource{Resource: "version"}, "", errors.New("x")), false},
		{"unreachable is fatal", &net.OpError{Op: "dial", Err: errors.New("connection refused")}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cs := fake.NewSimpleClientset()
			if tt.err != nil {
				cs.PrependReactor("get", "version", func(k8stesting.Action) (bool, runtime.Object, error) {
					return true, nil, tt.err
				})
			}
			err := Preflight(cs)
			if (err != nil) != tt.wantErr {
				t.Errorf("Preflight err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// Every resource the scan loop records must be covered by RequiredPermissions,
// otherwise `klarity rbac` would print a role that still yields denials.
func TestRequiredPermissionsCoverAllResources(t *testing.T) {
	covered := map[string]bool{}
	for _, p := range RequiredPermissions {
		for _, v := range p.Verbs {
			if v != "get" && v != "list" {
				t.Errorf("non-read verb %q in RequiredPermissions", v)
			}
		}
		for _, r := range p.Resources {
			covered[r] = true
		}
	}
	for _, r := range []string{ResNamespaces, ResNodes, ResPods, ResPodLogs, ResDeployments, ResHPAs,
		ResServices, ResEndpoints, ResEvents, ResQuotas, ResPVCs, ResDaemonSets, ResStatefulSets, ResJobs, ResCronJobs} {
		if !covered[r] {
			t.Errorf("resource %q missing from RequiredPermissions", r)
		}
	}
}
