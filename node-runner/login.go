package main

import (
	"context"
	"errors"
	"net/url"
	"os/exec"
	"regexp"
	"strings"

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/protocol"
)

// Require an HTTP status context. A bare number could be part of a challenge.
var forbiddenStatus = regexp.MustCompile(`(?i)\b(?:HTTP(?:/[0-9.]+)?(?: status(?: code)?)?|response status(?: code)?|status code)[:= ]+403[^[:alnum:]_]|\bstatus[:= ]+403 +forbidden\b`)

type loginOutput struct {
	send      func([]byte) error
	stream    *devicesecrets.Stream
	tail      []byte
	forbidden bool
}

func (o *loginOutput) Write(p []byte) (int, error) { return len(p), o.send(p) }

func (o *loginOutput) write(p []byte) error {
	if !o.forbidden {
		o.tail = append(o.tail, p...)
		o.forbidden = forbiddenStatus.Match(o.tail)
		n := copy(o.tail, o.tail[max(0, len(o.tail)-64):])
		clear(o.tail[n:])
		o.tail = o.tail[:n]
	}
	if o.stream != nil {
		return o.stream.Prompt(p)
	}
	return o.send(p)
}

func (o *loginOutput) result(ctx context.Context, err error) string {
	// At EOF a final status without a newline is complete.
	o.forbidden = o.forbidden || forbiddenStatus.Match(append(o.tail, '\n'))
	clear(o.tail)
	switch ctx.Err() {
	case context.Canceled:
		return "login_cancelled"
	case context.DeadlineExceeded:
		return "login_timeout"
	}
	if err == nil {
		return ""
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return "login_start_failed"
	}
	if exit.ExitCode() > 0 && o.forbidden {
		return "login_forbidden"
	}
	return "login_failed"
}

func (d *deviceOperations) runLogin(ctx context.Context, input <-chan protocol.Message, m protocol.Message, e engine, output func([]byte) error) error {
	items, err := d.conn.secrets.LoginProxies()
	if err != nil {
		return errors.New("login_start_failed")
	}
	defer protocol.ClearCredentials(items)
	env := append(managedEnv(e), "NO_BROWSER=true", "TERM=xterm-256color")
	out := loginOutput{send: output}
	if len(items) > 0 {
		for _, item := range items {
			value := string(item.Value)
			if !validProxyEnv(item.Name, value) {
				return errors.New("login_start_failed")
			}
			env = withEnv(env, item.Name, value)
			env = withEnv(env, strings.ToLower(item.Name), value)
		}
		// Some clients report the decoded proxy password without the URL.
		masks := items
		for _, item := range items {
			if proxy, parseErr := url.Parse(string(item.Value)); parseErr == nil && proxy.User != nil {
				if password, ok := proxy.User.Password(); ok {
					masks = append(masks, protocol.Credential{Name: item.Name, Value: []byte(password)})
				}
			}
		}
		matcher := devicesecrets.NewMatcher(masks)
		protocol.ClearCredentials(masks[len(items):])
		defer matcher.Clear()
		out.stream = matcher.Stream(&out)
	}
	defer clear(env)
	err = runPTY(ctx, input, m.Rows, m.Cols, out.write, e.Executable, progressFirst(e.home, managedHome()), e.commandArgs(managedTools[m.Tool].login), env)
	if out.stream != nil && err == nil {
		err = out.stream.Finish()
	}
	if code := out.result(ctx, err); code != "" {
		return errors.New(code)
	}
	return nil
}
