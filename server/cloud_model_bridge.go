package main

import (
	"io"
	"net/http"
)

type modelLease struct{}

func (a *app) issueModelLease(l *modelLease) string {
	token := id() + id()
	a.modelLeases.Store(token, l)
	return token
}
func (a *app) proxyStream(w http.ResponseWriter, ticket string, body io.Reader, value []byte, anthropic bool) {
	if !forwardStream(w, body, value, anthropic, 32<<20) {
		// A provider/SDK retry cannot turn an unsafe partial reply into success.
		a.modelLeases.Delete(ticket)
	}
}
