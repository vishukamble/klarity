package cmd

import "testing"

func TestRBACSubjectFromFlags(t *testing.T) {
	tests := []struct {
		name            string
		user, group, sa string
		wantKind        string
		wantNS          string
		wantErr         bool
	}{
		{name: "none → placeholder", wantKind: ""},
		{name: "user", user: "alice@example.com", wantKind: "User"},
		{name: "group", group: "sre", wantKind: "Group"},
		{name: "service account", sa: "ops/klarity", wantKind: "ServiceAccount", wantNS: "ops"},
		{name: "sa missing slash", sa: "klarity", wantErr: true},
		{name: "sa empty name", sa: "ops/", wantErr: true},
		{name: "two subjects", user: "a", group: "b", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := rbacSubjectFromFlags(tt.user, tt.group, tt.sa)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && (got.Kind != tt.wantKind || got.Namespace != tt.wantNS) {
				t.Errorf("got %+v, want kind=%q ns=%q", got, tt.wantKind, tt.wantNS)
			}
		})
	}
}
