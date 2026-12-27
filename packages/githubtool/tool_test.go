package githubtool

import (
	"os/exec"
	"strings"
	"testing"
)

func TestGitHubEnvironment(t *testing.T) {
	t.Setenv("GH_TOKEN", "fixture")
	t.Setenv("GH_BROWSER", "unexpected")
	t.Setenv("GIT_CONFIG_COUNT", "1")
	cli := CLI{Configure: func(cmd *exec.Cmd) { cmd.Env = []string{"NO_PROXY=localhost"} }}
	env := strings.Join(cli.Command(t.Context(), "gh").Env, "\n")
	for _, bad := range []string{"GH_TOKEN=", "GIT_CONFIG_COUNT=", "unexpected"} {
		if strings.Contains(env, bad) {
			t.Fatalf("leaked %s", bad)
		}
	}
	if !strings.Contains(env, "GH_BROWSER=false") || !strings.Contains(env, "NO_PROXY=localhost") {
		t.Fatal("lost controlled environment")
	}
}
