package scheduler

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSchedulerDependencyBoundary prevents unused Redis clients from inflating every scheduler build.
func TestSchedulerDependencyBoundary(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	require.NoError(t, err, string(out))
	for _, name := range strings.Fields(string(out)) {
		if name == "github.com/gomodule/redigo/redis" || strings.HasPrefix(name, "github.com/redis/go-redis/") || name == "goforj.dev/cache/driver/rediscache" {
			t.Fatalf("scheduler imports optional driver dependency %s", name)
		}
	}
}

// TestSchedulerRedisDependencies includes test helpers and generated examples in the client migration.
func TestSchedulerRedisDependencies(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-test", "./...").CombinedOutput()
	require.NoError(t, err, string(out))
	for _, name := range strings.Fields(string(out)) {
		if strings.HasPrefix(name, "github.com/redis/go-redis/") || strings.HasPrefix(name, "github.com/go-redis/redis/") {
			t.Fatalf("scheduler still imports %s", name)
		}
	}
}
