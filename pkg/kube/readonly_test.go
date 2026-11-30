package kube

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

type recordingRT struct {
	mu    sync.Mutex
	calls []string
}

func (r *recordingRT) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.calls = append(r.calls, req.Method)
	r.mu.Unlock()
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}}, nil
}

type closeTracker struct {
	io.Reader
	closed bool
}

func (c *closeTracker) Close() error { c.closed = true; return nil }

func TestReadOnlyTransport_Methods(t *testing.T) {
	tests := []struct {
		method  string
		allowed bool
	}{
		{http.MethodGet, true},
		{http.MethodHead, true},
		{http.MethodOptions, true},
		{http.MethodPost, false},
		{http.MethodPut, false},
		{http.MethodPatch, false},
		{http.MethodDelete, false},
		{"CONNECT", false},
	}
	for _, tt := range tests {
		t.Run(tt.method, func(t *testing.T) {
			inner := &recordingRT{}
			rt := ReadOnlyTransport(inner)
			body := &closeTracker{Reader: strings.NewReader("payload")}
			req, _ := http.NewRequest(tt.method, "https://api.example/api/v1/namespaces/x/pods", body)

			resp, err := rt.RoundTrip(req)
			if tt.allowed {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				resp.Body.Close()
				if len(inner.calls) != 1 {
					t.Fatalf("inner transport called %d times, want 1", len(inner.calls))
				}
				return
			}
			if !errors.Is(err, ErrMutationBlocked) {
				t.Fatalf("err = %v, want ErrMutationBlocked", err)
			}
			if len(inner.calls) != 0 {
				t.Fatalf("blocked %s reached the inner transport", tt.method)
			}
			if !body.closed {
				t.Error("request body not closed on blocked request")
			}
		})
	}
}

// writeKubeconfig writes a minimal kubeconfig pointing at server.
func writeKubeconfig(t *testing.T, server string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config")
	content := `apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: ` + server + `
contexts:
- name: test-ctx
  context:
    cluster: test
    user: test
users:
- name: test
  user:
    token: fake-token
current-context: test-ctx
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBuildRestConfig_DefaultsAndTimeout(t *testing.T) {
	path := writeKubeconfig(t, "https://127.0.0.1:1")

	cfg, err := BuildRestConfig(path, "test-ctx", ClientOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Timeout != DefaultRequestTimeout {
		t.Errorf("Timeout = %v, want %v", cfg.Timeout, DefaultRequestTimeout)
	}
	if cfg.QPS != defaultQPS || cfg.Burst != defaultBurst {
		t.Errorf("QPS/Burst = %v/%v, want defaults", cfg.QPS, cfg.Burst)
	}
	if cfg.WrapTransport == nil {
		t.Fatal("read-only transport not installed")
	}

	cfg, err = BuildRestConfig(path, "test-ctx", ClientOptions{Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Timeout != 5*time.Second {
		t.Errorf("Timeout = %v, want 5s", cfg.Timeout)
	}
}

func TestBuildRestConfig_UnknownContext(t *testing.T) {
	path := writeKubeconfig(t, "https://127.0.0.1:1")
	if _, err := BuildRestConfig(path, "nope", ClientOptions{}); err == nil {
		t.Fatal("expected error for unknown context")
	}
}

func TestBuildRestConfig_MultiPathKubeconfig(t *testing.T) {
	path := writeKubeconfig(t, "https://127.0.0.1:1")
	missing := filepath.Join(t.TempDir(), "missing")
	joined := missing + string(os.PathListSeparator) + path
	if _, err := BuildRestConfig(joined, "test-ctx", ClientOptions{}); err != nil {
		t.Fatalf("multi-path KUBECONFIG should resolve context from second file: %v", err)
	}
}

// End-to-end: a real clientset against a local API stub. Reads go through;
// any write is stopped client-side and never reaches the server.
func TestClientset_WritesNeverReachServer(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"kind":"PodList","apiVersion":"v1","metadata":{},"items":[]}`))
	}))
	defer srv.Close()

	csI, err := BuildClientset(writeKubeconfig(t, srv.URL), "test-ctx")
	if err != nil {
		t.Fatal(err)
	}
	cs := csI.(*kubernetes.Clientset)
	ctx := context.Background()

	if _, err := cs.CoreV1().Pods("default").List(ctx, metav1.ListOptions{}); err != nil {
		t.Fatalf("list should succeed: %v", err)
	}
	err = cs.CoreV1().Pods("default").Delete(ctx, "victim", metav1.DeleteOptions{})
	if !errors.Is(err, ErrMutationBlocked) && !strings.Contains(err.Error(), ErrMutationBlocked.Error()) {
		t.Fatalf("delete err = %v, want ErrMutationBlocked", err)
	}

	mu.Lock()
	defer mu.Unlock()
	for _, s := range seen {
		if !strings.HasPrefix(s, "GET ") {
			t.Errorf("server received non-GET request: %s", s)
		}
	}
	if len(seen) != 1 {
		t.Errorf("server saw %d requests, want 1 (the list): %v", len(seen), seen)
	}
}
