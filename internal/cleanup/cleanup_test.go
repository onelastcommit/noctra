package cleanup

import (
	"errors"
	"reflect"
	"testing"
)

func TestSplitByOpenPR_KeepsABranchWhoseLookupFailed(t *testing.T) {
	lookupErr := map[string]error{"noctra/b": errors.New("gh: not logged in")}
	open := map[string]bool{"noctra/c": true}
	withPR, safe := splitByOpenPR([]string{"noctra/a", "noctra/b", "noctra/c"}, func(b string) (bool, error) {
		return open[b], lookupErr[b]
	})
	if want := []string{"noctra/b", "noctra/c"}; !reflect.DeepEqual(withPR, want) {
		t.Errorf("withPR = %v, want %v", withPR, want)
	}
	if want := []string{"noctra/a"}; !reflect.DeepEqual(safe, want) {
		t.Errorf("safe = %v, want %v", safe, want)
	}
}
