package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/protocol"
)

type secretInjection struct {
	items   []protocol.Credential
	matcher *devicesecrets.Matcher
}

func (i *secretInjection) close() {
	protocol.ClearCredentials(i.items)
	if i.matcher != nil {
		i.matcher.Clear()
	}
}

func (i *secretInjection) prepare() string {
	var instructions strings.Builder
	i.matcher = devicesecrets.NewMatcher(i.items)
	for _, c := range i.items {
		fmt.Fprintf(&instructions, "\nCredential: $%s.", c.Name)
	}
	return instructions.String()
}
func (i *secretInjection) run(cmd *exec.Cmd, box *userContainer, started func()) (error, error) {
	if i.matcher != nil {
		// For docker exec, --env NAME inherits from this client process. Values
		// must never be placed on the docker command line or in container config.
		if box != nil {
			cmd.Env = os.Environ()
		}
		for _, c := range i.items {
			cmd.Env = append(cmd.Env, c.Name+"="+string(c.Value))
			clear(c.Value)
		}
	}
	var stdout, stderr *devicesecrets.Stream
	if i.matcher != nil {
		stdout = i.matcher.Stream(cmd.Stdout)
		stderr = i.matcher.Stream(cmd.Stderr)
		cmd.Stdout, cmd.Stderr = stdout, stderr
	}
	err := cmd.Start()
	if i.matcher != nil {
		clear(cmd.Env[len(cmd.Env)-len(i.items):])
		cmd.Env = nil
	}
	if err == nil {
		started()
		err = cmd.Wait()
	}
	var cleanup error
	if stdout != nil {
		cleanup = errors.Join(cleanup, stdout.Finish(), stderr.Finish())
	}
	return err, cleanup
}
