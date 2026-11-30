package cmd

import (
	"testing"

	"github.com/vishukamble/klarity/pkg/diagnosis"
)

func TestWithoutCategory_DropsRolloutRisk(t *testing.T) {
	in := []diagnosis.Finding{
		{Category: diagnosis.CategoryCrashLoop},
		{Category: diagnosis.CategoryRolloutRisk},
		{Category: diagnosis.CategoryDeploymentRollout},
	}
	got := withoutCategory(in, diagnosis.CategoryRolloutRisk)
	if len(got) != 2 {
		t.Fatalf("got %d findings, want 2", len(got))
	}
	for _, f := range got {
		if f.Category == diagnosis.CategoryRolloutRisk {
			t.Errorf("rollout risk not removed")
		}
	}
	if len(in) != 3 || in[1].Category != diagnosis.CategoryRolloutRisk {
		t.Errorf("input slice was modified")
	}
}
