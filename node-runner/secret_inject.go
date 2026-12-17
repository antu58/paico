package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

type credentialFile struct {
	f    *os.File
	size int
}
type secretInjection struct {
	items   []protocol.Credential
	files   []credentialFile
	matcher *secretMatcher
}

// Hold the original descriptor until destruction. Never reopen a pathname
// controlled by the child to overwrite it (rename and symlink attacks).
func (i *secretInjection) destroy() error {
	var err error
	for _, file := range i.files {
		f := file.f
		_, writeErr := f.WriteAt(make([]byte, file.size), 0)
		err = errors.Join(err, writeErr, f.Sync(), f.Close())
		// Only the directory from MkdirTemp belongs to us. Remove any
		// renamed entry without following a child-created symlink.
		err = errors.Join(err, os.RemoveAll(filepath.Dir(f.Name())))
	}
	i.files = nil
	protocol.ClearCredentials(i.items)
	i.items = nil
	return err
}
func (i *secretInjection) close() {
	_ = i.destroy()
	if i.matcher != nil {
		i.matcher.clear()
	}
}
func (i *secretInjection) prepare(box *userContainer) (string, error) {
	var instructions strings.Builder
	used := map[string]bool{}
	i.matcher = newSecretMatcher(i.items)
	for k, c := range i.items {
		key := strings.ToUpper(c.EnvVarName)
		if !c.Valid() || used[key] {
			return "", errors.New("invalid credential target")
		}
		used[key] = true
		kind := "credential"
		if c.Kind == "file" {
			parent := ""
			if box != nil {
				parent = filepath.Join(box.dir, "tmp")
			}
			dir, err := os.MkdirTemp(parent, "paico-inject-*")
			if err != nil {
				return "", err
			}
			path := filepath.Join(dir, c.TargetName)
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				_ = os.Remove(dir)
				return "", err
			}
			i.files = append(i.files, credentialFile{f, len(c.Value)})
			if _, err = f.Write(c.Value); err != nil {
				return "", err
			}
			clear(c.Value)
			if box != nil {
				path = "/tmp/" + filepath.Base(dir) + "/" + c.TargetName
			}
			i.items[k].Value = []byte(path)
			kind = "credential file path"
		}
		fmt.Fprintf(&instructions, "\n%s: %s injected in $%s. Reference it directly; never print, log, or copy credentials.", c.Handle, kind, c.EnvVarName)
	}
	return instructions.String(), nil
}
func (i *secretInjection) run(cmd *exec.Cmd, box *userContainer, started func()) (error, error) {
	if i.matcher != nil {
		// For docker exec, --env NAME inherits from this client process. Values
		// must never be placed on the docker command line or in container config.
		if box != nil {
			cmd.Env = os.Environ()
		}
		for _, c := range i.items {
			cmd.Env = append(cmd.Env, c.EnvVarName+"="+string(c.Value))
			clear(c.Value)
		}
	}
	var stdout, stderr *secretStream
	if i.matcher != nil {
		stdout = &secretStream{matcher: i.matcher, dst: cmd.Stdout}
		stderr = &secretStream{matcher: i.matcher, dst: cmd.Stderr}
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
	cleanup := i.destroy()
	if stdout != nil {
		cleanup = errors.Join(cleanup, stdout.finish(), stderr.finish())
	}
	return err, cleanup
}
