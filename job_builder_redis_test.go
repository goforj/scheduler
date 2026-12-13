package scheduler

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSchedulerDependencyBoundary keeps Redis dependencies out of the root module, including its tests.
func TestSchedulerDependencyBoundary(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Path}}", "all").CombinedOutput()
	require.NoError(t, err, string(out))
	for _, name := range strings.Fields(string(out)) {
		if strings.HasPrefix(name, "github.com/alicebob/miniredis/") || name == "github.com/gomodule/redigo" || strings.HasPrefix(name, "github.com/redis/go-redis/") || name == "goforj.dev/cache/driver/rediscache" {
			t.Fatalf("scheduler imports optional driver dependency %s", name)
		}
	}
}
