//go:build !linux

package main

import "context"

func mountWorkspace(context.Context, string, string) (string, func() error) { return "", nil }
