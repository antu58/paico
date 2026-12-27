package main

import (
	"errors"
	"fmt"
	"io"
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
func (i *secretInjection) run(cmd *exec.Cmd, activity workerActivity, session *nativeSession, started func()) (error, error) {
	if i.matcher != nil {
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
	cmd.Stdout = io.MultiWriter(activity, cmd.Stdout)
	cmd.Stderr = io.MultiWriter(activity, cmd.Stderr)
	if session != nil {
		if err := session.pipes(cmd); err != nil {
			return err, nil
		}
		defer session.close()
	}
	err := cmd.Start()
	if i.matcher != nil {
		clear(cmd.Env[len(cmd.Env)-len(i.items):])
		cmd.Env = nil
	}
	if err == nil {
		started()
		if session != nil {
			err = session.run(cmd)
		} else {
			err = cmd.Wait()
		}
	}
	var cleanup error
	if stdout != nil {
		cleanup = errors.Join(cleanup, stdout.Finish(), stderr.Finish())
	}
	return err, cleanup
}
