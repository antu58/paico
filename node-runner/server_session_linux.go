package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/sys/unix"
)

const serverClient = "skiff-local-cli"

var unavailable = errors.New("登录服务暂时不可用")

type serverAuth struct {
	config
	client http.Client
}

func (a *serverAuth) request(path string, body any, bearer string, out any) error {
	method := "GET"
	var data []byte
	mime := "application/json"
	if body != nil {
		method = "POST"
		if v, ok := body.(url.Values); ok {
			data = []byte(v.Encode())
			mime = "application/x-www-form-urlencoded"
		} else {
			data, _ = json.Marshal(body)
		}
	}
	req, err := http.NewRequest(method, a.Server+path, bytes.NewReader(data))
	if err != nil {
		return unavailable
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", a.Server)
	req.Header.Set("Content-Type", mime)
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return unavailable
	}
	defer resp.Body.Close()
	d := json.NewDecoder(io.LimitReader(resp.Body, 128<<10))
	if resp.StatusCode != 200 {
		var fail struct{ Error string }
		if path == "/oauth2/token" && (resp.StatusCode == 400 || resp.StatusCode == 401) && d.Decode(&fail) == nil {
			switch fail.Error {
			case "invalid_client", "invalid_scope", "unauthorized_client", "invalid_request":
				return errors.New("授权请求被拒绝，请检查登录配置")
			case "invalid_grant", "invalid_token", "login_required":
				return loginRequired
			}
		}
		return unavailable
	}
	if out != nil && d.Decode(out) != nil {
		return unavailable
	}
	return nil
}

type grant struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	TTL     int    `json:"expires_in"`
}

func (a *serverAuth) exchange(v url.Values) (grant, error) {
	v.Set("client_id", serverClient)
	v.Set("resource", a.Server+"/api/skiff")
	var g grant
	err := a.request("/oauth2/token", v, "", &g)
	if err != nil {
		return grant{}, err
	}
	if g.Refresh == "" {
		g.Refresh = v.Get("refresh_token")
	}
	if int64(g.TTL) > int64((1<<63-1)/time.Second) || g.Access == "" || g.Refresh == "" || len(g.Access) > 32768 || len(g.Refresh) > 32768 || strings.ContainsAny(g.Access+g.Refresh, "\r\n\x00") || g.TTL <= 0 {
		return grant{}, unavailable
	}
	return g, nil
}

func (a *serverAuth) refresh(key string) (grant, error) {
	return a.exchange(url.Values{"grant_type": {"refresh_token"}, "refresh_token": {key}})
}

func (a *serverAuth) login() (grant, error) {
	in := bufio.NewScanner(os.Stdin)
	fmt.Fprint(os.Stderr, "邮箱：")
	if !in.Scan() {
		return grant{}, loginRequired
	}
	email := strings.TrimSpace(in.Text())
	verifier, state := rand.Text()+rand.Text(), rand.Text()
	digest := sha256.Sum256([]byte(verifier))
	redirect := a.Server + "/skiff/callback"
	q := url.Values{
		"client_id": {serverClient},
		"resource":  {a.Server + "/api/skiff"}, "redirect_uri": {redirect},
		"scope": {"openid profile skiff.access"}, "response_type": {"code"}, "state": {state},
		"nonce":          {rand.Text()},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(digest[:])}, "code_challenge_method": {"S256"},
	}
	var challenge struct {
		ID string `json:"login_challenge"`
	}
	if a.request("/oauth2/authorize?"+q.Encode(), nil, "", &challenge) != nil || challenge.ID == "" {
		return grant{}, unavailable
	}
	p := map[string]string{"identifier": email, "login_challenge": challenge.ID}
	if a.request("/login/codes", p, "", nil) != nil {
		return grant{}, errors.New("验证码发送失败，请稍后重试")
	}
	code, err := readCode(in)
	if err != nil {
		return grant{}, err
	}
	p["verification_code"] = code
	var result struct {
		Redirect string            `json:"redirect_uri"`
		Params   map[string]string `json:"response_parameters"`
	}
	if a.request("/login", p, "", &result) != nil || result.Redirect != redirect || result.Params["state"] != state || result.Params["code"] == "" {
		return grant{}, errors.New("登录验证失败，请重新登录")
	}
	g, err := a.exchange(url.Values{"grant_type": {"authorization_code"}, "code": {result.Params["code"]}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	if err != nil {
		return grant{}, err
	}
	var me struct {
		User string `json:"user_id"`
		Seat *struct{ Status string }
	}
	if a.request("/api/me", nil, g.Access, &me) != nil || me.User != a.UserID || me.Seat != nil && me.Seat.Status != "active" {
		return grant{}, errors.New("无法确认节点所属账号")
	}
	return g, nil
}

func readCode(in *bufio.Scanner) (string, error) {
	if term, err := unix.IoctlGetTermios(0, unix.TCGETS); err == nil {
		hidden := *term
		hidden.Lflag &^= unix.ECHO
		if unix.IoctlSetTermios(0, unix.TCSETS, &hidden) != nil {
			return "", unsafeSession
		}
		defer unix.IoctlSetTermios(0, unix.TCSETS, term)
	} else if err != unix.ENOTTY {
		return "", unsafeSession
	}
	fmt.Fprint(os.Stderr, "邮箱验证码：")
	if !in.Scan() {
		return "", loginRequired
	}
	return strings.TrimSpace(in.Text()), nil
}

func runServerSession(c config, action, cli, name string) error {
	s, err := openSession(c)
	if err != nil {
		return err
	}
	defer s.Close()
	c.toolbox = newToolbox(c.StateDir)
	if cli != "" && action != "" {
		return os.ErrInvalid
	}
	if cli != "" && cli != "enable" {
		if c.localCLI(context.Background(), cli, name, "") != nil {
			return errors.New("本机操作失败")
		}
		return nil
	}
	a := serverAuth{c, http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	key, err := s.load()
	switch action {
	case "reset":
		return s.clear()
	case "logout":
		if e := s.clear(); e != nil {
			return e
		}
		if err == nil {
			g, e := a.refresh(key)
			if e != nil || a.request("/api/logout", struct{}{}, g.Access, nil) != nil {
				log.Print("本机已退出，远端注销未确认")
			}
		}
		return nil
	case "login":
		if err != nil && err != loginRequired && err != corruptSession {
			return err
		}
		a.client.Jar, _ = cookiejar.New(nil)
		g, e := a.login()
		if e != nil {
			return e
		}
		return s.save(g.Refresh)
	case "":
		if err != nil {
			return err
		}
	default:
		return os.ErrInvalid
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	tokens := newTokenSource("")
	lock, err := tokens.lockCache(c)
	if err != nil {
		return unsafeSession
	}
	defer lock.Close()
	rejected := make(chan struct{}, 1)
	var done chan error
	timer := time.NewTimer(0)
	defer timer.Stop()
	backoff := 5 * time.Second
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-done:
			var closeErr *websocket.CloseError
			if errors.As(err, &closeErr) && closeErr.Text == "DEVICE_REVOKED" {
				if e := s.clear(); e != nil {
					return e
				}
				return loginRequired
			}
			return nil
		case <-rejected:
			if time.Since(last) < 10*time.Second {
				continue
			}
		case <-timer.C:
		}
		last = time.Now()
		// Finish a started rotation even on SIGTERM. Never publish an unsaved grant.
		g, e := a.refresh(key)
		if e == loginRequired {
			if err = s.clear(); err != nil {
				return err
			}
			return loginRequired
		}
		if e != nil {
			if e != unavailable || cli != "" {
				return e
			}
			log.Print("续期暂不可用，稍后重试")
			timer.Reset(backoff)
			backoff = min(2*backoff, time.Minute)
			continue
		}
		for attempt := 0; attempt < 3; attempt++ {
			if err = s.save(g.Refresh); err == nil || attempt == 2 {
				break
			}
			time.Sleep(time.Second)
		}
		if err != nil {
			return unsafeSession
		}
		backoff = 5 * time.Second
		key = g.Refresh
		if cli != "" {
			if c.localCLI(ctx, cli, name, g.Access) != nil {
				return errors.New("本机启用失败")
			}
			return nil
		}
		tokens.set(g.Access)
		ttl := time.Duration(g.TTL) * time.Second
		timer.Reset(ttl - min(ttl/3, time.Minute))
		if done == nil {
			done = make(chan error, 1)
			go func() { defer close(done); done <- runConnections(ctx, c, tokens, &nodeTelemetry{}, rejected) }()
			defer func() { cancel(); <-done }()
		}
	}
}
