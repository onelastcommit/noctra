package pipeline

import (
	"testing"

	"github.com/onelastcommit/noctra/internal/config"
)

func TestPlanConfirmLabelMissing(t *testing.T) {
	tests := []struct {
		name    string
		label   string
		labelID string
		want    bool
	}{
		{"default label never created", config.DefaultPlanConfirmLabel, "", false},
		{"default label found", config.DefaultPlanConfirmLabel, "id-1", false},
		{"chosen label not found", "needs-plan", "", true},
		{"chosen label found", "needs-plan", "id-1", false},
		{"no label", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := planConfirmLabelMissing(tt.label, tt.labelID); got != tt.want {
				t.Errorf("planConfirmLabelMissing(%q, %q) = %v, want %v", tt.label, tt.labelID, got, tt.want)
			}
		})
	}
}
