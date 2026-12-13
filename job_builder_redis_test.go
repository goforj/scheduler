package scheduler

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSchedulerDependencyBoundary checks the root manifest independently of sibling workspace modules.
func TestSchedulerDependencyBoundary(t *testing.T) {
	out, err := exec.Command("go", "mod", "edit", "-json", "go.mod").Output()
	require.NoError(t, err)
	var manifest struct {
		Require []struct{ Path string }
	}
	require.NoError(t, json.Unmarshal(out, &manifest))
	for _, dep := range manifest.Require {
		for _, optional := range []string{
			"github.com/alicebob/miniredis",
			"github.com/gomodule/redigo",
			"github.com/redis/go-redis",
			"github.com/go-redis/redis",
			"goforj.dev/cache/driver/rediscache",
		} {
			if dep.Path == optional || strings.HasPrefix(dep.Path, optional+"/") {
				t.Errorf("root go.mod requires optional Redis dependency %s", dep.Path)
			}
		}
	}
}
