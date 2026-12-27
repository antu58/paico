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
		matcher := loginMatcher(items)
		defer matcher.Clear()
		out.stream = matcher.Stream(&out)
	}
	defer clear(env)
	args := managedTools[m.Tool].login
	if m.Tool == "pi-agent" {
		args, env = d.config.piWeb(args, env)
	}
	err = runPTY(ctx, input, m.Rows, m.Cols, out.write, e.Executable, progressFirst(e.home, managedHome()), e.commandArgs(args), env)
	if out.stream != nil && err == nil {
		err = out.stream.Finish()
	}
	if code := out.result(ctx, err); code != "" {
		return errors.New(code)
	}
	return nil
}

func loginMatcher(items []protocol.Credential) *devicesecrets.Matcher {
	// Clients may echo the decoded password or the original URL spelling alone.
	var passwords []protocol.Credential
	for _, item := range items {
		// url.Parse rejects unescaped UTF-8 in userinfo. Isolate it before decoding.
		authority := string(item.Value)
		if _, rest, ok := strings.Cut(authority, "://"); ok {
			authority = rest
		}
		authority = strings.TrimPrefix(authority, "//")
		if end := strings.IndexAny(authority, "/?#"); end >= 0 {
			authority = authority[:end]
		}
		at := strings.LastIndexByte(authority, '@')
		if at < 0 {
			continue
		}
		_, raw, _ := strings.Cut(authority[:at], ":")
		if raw == "" {
			continue
		}
		passwords = append(passwords, protocol.Credential{Name: item.Name, Value: []byte(raw)})
		if decoded, err := url.PathUnescape(raw); err == nil && decoded != raw {
			passwords = append(passwords, protocol.Credential{Name: item.Name, Value: []byte(decoded)})
		}
	}
	defer protocol.ClearCredentials(passwords)
	return devicesecrets.NewLoginMatcher(items, passwords)
}
