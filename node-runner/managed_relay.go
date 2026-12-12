package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

// A private per-job loopback endpoint avoids pinning a gateway bearer in a
// long-running managed Pi process. It accepts only the model API and its
// randomly generated job capability; the caller never receives a fresh token.
func managedRelay(ctx context.Context, c config, tokens *tokenSource) (string, string, func(), error) {
	target, err := url.Parse(c.Server)
	if err != nil {
		return "", "", nil, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", "", nil, err
	}
	var keyBytes [32]byte
	if _, err = rand.Read(keyBytes[:]); err != nil {
		listener.Close()
		return "", "", nil, err
	}
	key := hex.EncodeToString(keyBytes[:])
	proxy := &httputil.ReverseProxy{FlushInterval: -1, Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Host = target.Host
		r.Out.Header.Del("Cookie")
		r.Out.Header.Set("Authorization", "Bearer "+tokens.get())
		r.Out.Header.Set("X-Skiff-Node-Id", c.NodeID)
	}, ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
		http.Error(w, "managed model unavailable", 502)
	}}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 << 10, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != listener.Addr().String() || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+key)) != 1 {
			http.Error(w, "unauthorized", 401)
			return
		}
		if !((r.Method == "POST" && r.URL.Path == managedLLMPath+"/chat/completions") || (r.Method == "GET" && r.URL.Path == managedLLMPath+"/models")) {
			http.NotFound(w, r)
			return
		}
		proxy.ServeHTTP(w, r)
	})}
	go server.Serve(listener)
	stop := func() { _ = server.Close() }
	go func() { <-ctx.Done(); stop() }()
	return "http://" + listener.Addr().String() + managedLLMPath, key, stop, nil
}
