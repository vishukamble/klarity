package output

import (
	"fmt"
	"io"
	"strings"

	"github.com/vishukamble/klarity/pkg/kube"
)

// RBACSubject identifies who the generated binding grants access to.
// Kind is "User", "Group" or "ServiceAccount"; Namespace is only used for
// ServiceAccount. An empty Kind emits a placeholder subject.
type RBACSubject struct {
	Kind      string
	Name      string
	Namespace string
}

// RenderRBAC writes a ClusterRole (+ ClusterRoleBinding) granting exactly the
// read-only permissions klarity uses, derived from kube.RequiredPermissions.
// It only prints YAML; applying it is left to the user.
func RenderRBAC(w io.Writer, roleName string, subj RBACSubject) {
	var b strings.Builder
	b.WriteString("# Minimal read-only access for klarity. Review, then apply with:\n")
	b.WriteString("#   klarity rbac | kubectl apply -f -\n")
	b.WriteString("# Only get/list verbs — klarity never creates, updates, patches or deletes.\n")
	b.WriteString("apiVersion: rbac.authorization.k8s.io/v1\n")
	b.WriteString("kind: ClusterRole\n")
	b.WriteString("metadata:\n")
	fmt.Fprintf(&b, "  name: %s\n", roleName)
	b.WriteString("rules:\n")
	for _, p := range kube.RequiredPermissions {
		fmt.Fprintf(&b, "  - apiGroups: [%q]\n", p.APIGroup)
		fmt.Fprintf(&b, "    resources: [%s]\n", strings.Join(p.Resources, ", "))
		fmt.Fprintf(&b, "    verbs: [%s]\n", strings.Join(p.Verbs, ", "))
	}
	b.WriteString("---\n")
	b.WriteString("apiVersion: rbac.authorization.k8s.io/v1\n")
	b.WriteString("kind: ClusterRoleBinding\n")
	b.WriteString("metadata:\n")
	fmt.Fprintf(&b, "  name: %s\n", roleName)
	b.WriteString("roleRef:\n")
	b.WriteString("  apiGroup: rbac.authorization.k8s.io\n")
	b.WriteString("  kind: ClusterRole\n")
	fmt.Fprintf(&b, "  name: %s\n", roleName)
	b.WriteString("subjects:\n")
	switch subj.Kind {
	case "ServiceAccount":
		b.WriteString("  - kind: ServiceAccount\n")
		fmt.Fprintf(&b, "    name: %s\n", subj.Name)
		fmt.Fprintf(&b, "    namespace: %s\n", subj.Namespace)
	case "User", "Group":
		fmt.Fprintf(&b, "  - kind: %s\n", subj.Kind)
		fmt.Fprintf(&b, "    name: %s\n", subj.Name)
		b.WriteString("    apiGroup: rbac.authorization.k8s.io\n")
	default:
		b.WriteString("  # Replace with the identity klarity runs as (use --user, --group or --service-account).\n")
		b.WriteString("  - kind: Group\n")
		b.WriteString("    name: REPLACE-ME\n")
		b.WriteString("    apiGroup: rbac.authorization.k8s.io\n")
	}
	_, _ = io.WriteString(w, b.String())
}
