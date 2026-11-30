package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/vishukamble/klarity/pkg/output"
)

var (
	flagRBACName  string
	flagRBACUser  string
	flagRBACGroup string
	flagRBACSA    string
)

var rbacCmd = &cobra.Command{
	Use:   "rbac",
	Short: "Print the minimal read-only RBAC role klarity needs",
	Long: `Prints a ClusterRole and ClusterRoleBinding (YAML) granting exactly the
get/list permissions klarity uses — nothing more. klarity does not apply it;
review the output and apply it yourself, for example:

  klarity rbac --group sre-oncall | kubectl apply --context prod-eu -f -

Scans report "No RBAC access to ..." for any resource this role would cover.`,
	Args: cobra.NoArgs,
	RunE: runRBAC,
}

func init() {
	rbacCmd.Flags().StringVar(&flagRBACName, "name", "klarity-reader", "name of the ClusterRole and binding")
	rbacCmd.Flags().StringVar(&flagRBACUser, "user", "", "bind the role to this user")
	rbacCmd.Flags().StringVar(&flagRBACGroup, "group", "", "bind the role to this group")
	rbacCmd.Flags().StringVar(&flagRBACSA, "service-account", "", "bind the role to this service account (namespace/name)")
	rootCmd.AddCommand(rbacCmd)
}

func runRBAC(cmd *cobra.Command, _ []string) error {
	subj, err := rbacSubjectFromFlags(flagRBACUser, flagRBACGroup, flagRBACSA)
	if err != nil {
		return err
	}
	output.RenderRBAC(cmd.OutOrStdout(), flagRBACName, subj)
	return nil
}

func rbacSubjectFromFlags(user, group, sa string) (output.RBACSubject, error) {
	set := 0
	for _, v := range []string{user, group, sa} {
		if v != "" {
			set++
		}
	}
	if set > 1 {
		return output.RBACSubject{}, fmt.Errorf("use only one of --user, --group, --service-account")
	}
	switch {
	case user != "":
		return output.RBACSubject{Kind: "User", Name: user}, nil
	case group != "":
		return output.RBACSubject{Kind: "Group", Name: group}, nil
	case sa != "":
		ns, name, ok := strings.Cut(sa, "/")
		if !ok || ns == "" || name == "" {
			return output.RBACSubject{}, fmt.Errorf("--service-account must be namespace/name, got %q", sa)
		}
		return output.RBACSubject{Kind: "ServiceAccount", Namespace: ns, Name: name}, nil
	}
	return output.RBACSubject{}, nil
}
