package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"
)

const maxExternalResponseBodyBytes int64 = 1 << 20
const maxRequestBodyBytes int64 = 1 << 20

type externalRequestOptions struct {
	EndpointName string
	MaxBodyBytes int64
	Retry        bool
}

func newExternalHTTPClient(timeout time.Duration) *http.Client {
	return newExternalHTTPClientWithPolicy(timeout, false)
}

func newExternalHTTPClientWithPolicy(timeout time.Duration, allowPrivateTargets bool) *http.Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	// Identity-provider endpoints must not inherit an ambient proxy that could
	// bypass the destination-IP policy below.
	transport.Proxy = nil
	transport.DialContext = externalDialContext(allowPrivateTargets)
	transport.MaxIdleConns = 100
	transport.MaxIdleConnsPerHost = 10
	transport.IdleConnTimeout = 90 * time.Second
	transport.TLSHandshakeTimeout = 5 * time.Second
	transport.ResponseHeaderTimeout = timeout
	transport.ExpectContinueTimeout = time.Second
	return &http.Client{
		Timeout:   timeout,
		Transport: externalRoundTripper{base: transport, allowPrivateTargets: allowPrivateTargets},
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("external endpoint redirected too many times")
			}
			return validateExternalRequestURL(request.URL, allowPrivateTargets)
		},
	}
}

type externalRoundTripper struct {
	base                http.RoundTripper
	allowPrivateTargets bool
}

func (t externalRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	if err := validateExternalRequestURL(request.URL, t.allowPrivateTargets); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(request)
}

func externalDialContext(allowPrivateTargets bool) func(context.Context, string, string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("invalid external endpoint address: %w", err)
		}
		addresses, err := resolveExternalHost(ctx, host)
		if err != nil {
			return nil, err
		}
		var lastErr error
		for _, address := range addresses {
			if !allowPrivateTargets && !isPublicInternetAddress(address) {
				lastErr = fmt.Errorf("external endpoint resolved to a non-public address: %s", address)
				continue
			}
			connection, err := dialer.DialContext(ctx, network, net.JoinHostPort(address.String(), port))
			if err == nil {
				return connection, nil
			}
			lastErr = err
		}
		if lastErr == nil {
			lastErr = errors.New("external endpoint resolved to no usable addresses")
		}
		return nil, lastErr
	}
}

func resolveExternalHost(ctx context.Context, host string) ([]netip.Addr, error) {
	host = stringsTrimBrackets(host)
	if address, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{address.Unmap()}, nil
	}
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("resolve external endpoint: %w", err)
	}
	for index := range addresses {
		addresses[index] = addresses[index].Unmap()
	}
	return addresses, nil
}

func stringsTrimBrackets(value string) string {
	if len(value) >= 2 && value[0] == '[' && value[len(value)-1] == ']' {
		return value[1 : len(value)-1]
	}
	return value
}

func validateExternalRequestURL(target *url.URL, allowPrivateTargets bool) error {
	if target == nil || target.Hostname() == "" {
		return errors.New("external endpoint URL is invalid")
	}
	if target.Scheme != "https" && !(allowPrivateTargets && target.Scheme == "http") {
		return errors.New("external endpoint must use https")
	}
	if target.User != nil {
		return errors.New("external endpoint must not contain userinfo")
	}
	if address, err := netip.ParseAddr(stringsTrimBrackets(target.Hostname())); err == nil &&
		!allowPrivateTargets && !isPublicInternetAddress(address.Unmap()) {
		return errors.New("external endpoint must use a public address")
	}
	return nil
}

func isPublicInternetAddress(address netip.Addr) bool {
	address = address.Unmap()
	if !address.IsValid() || !address.IsGlobalUnicast() || address.IsPrivate() ||
		address.IsLoopback() || address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() ||
		address.IsMulticast() || address.IsUnspecified() {
		return false
	}
	for _, prefix := range blockedExternalAddressPrefixes {
		if prefix.Contains(address) {
			return false
		}
	}
	return true
}

var blockedExternalAddressPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeOAuthError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{
		"error":             code,
		"error_description": description,
	})
}

func decodeJSONRequest(w http.ResponseWriter, r *http.Request, target any) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBodyBytes))
	if err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			return errors.New("request body too large")
		}
		return errors.New("invalid json")
	}
	if err := rejectDuplicateJSONKeys(body); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("invalid json")
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("invalid json")
	}
	return nil
}

func rejectDuplicateJSONKeys(body []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	var visit func() error
	visit = func() error {
		token, err := decoder.Token()
		if err != nil {
			return errors.New("invalid json")
		}
		delimiter, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delimiter {
		case '{':
			keys := make(map[string]struct{})
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return errors.New("invalid json")
				}
				key, ok := keyToken.(string)
				if !ok {
					return errors.New("invalid json")
				}
				if _, duplicate := keys[key]; duplicate {
					return fmt.Errorf("duplicate json field %q", key)
				}
				keys[key] = struct{}{}
				if err := visit(); err != nil {
					return err
				}
			}
			if token, err = decoder.Token(); err != nil || token != json.Delim('}') {
				return errors.New("invalid json")
			}
		case '[':
			for decoder.More() {
				if err := visit(); err != nil {
					return err
				}
			}
			if token, err = decoder.Token(); err != nil || token != json.Delim(']') {
				return errors.New("invalid json")
			}
		default:
			return errors.New("invalid json")
		}
		return nil
	}
	if err := visit(); err != nil {
		return err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("invalid json")
	}
	return nil
}

func rejectDuplicateParameters(values url.Values) error {
	for name, entries := range values {
		if len(entries) > 1 {
			return fmt.Errorf("parameter %q must not be repeated", name)
		}
	}
	return nil
}

func rejectUnknownJSONFields(raw map[string]json.RawMessage, allowedFields ...string) error {
	allowed := make(map[string]struct{}, len(allowedFields))
	for _, field := range allowedFields {
		allowed[field] = struct{}{}
	}
	for field := range raw {
		if _, ok := allowed[field]; !ok {
			return fmt.Errorf("unknown json field %q", field)
		}
	}
	return nil
}

func doExternalJSON(client *http.Client, request *http.Request, target any, options externalRequestOptions) error {
	response, err := doExternalHTTP(client, request, options)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	endpointName := options.EndpointName
	if endpointName == "" {
		endpointName = "external endpoint"
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("%s returned %s", endpointName, response.Status)
	}
	return decodeLimitedJSON(response.Body, target, options.MaxBodyBytes)
}

func doExternalHTTP(client *http.Client, original *http.Request, options externalRequestOptions) (*http.Response, error) {
	if client == nil {
		client = newExternalHTTPClient(10 * time.Second)
	}
	attempts := 1
	if options.Retry && retryableExternalMethod(original.Method) {
		attempts = 3
	}

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		request, err := requestForAttempt(original, attempt)
		if err != nil {
			return nil, err
		}
		response, err := client.Do(request)
		if err == nil {
			if response.StatusCode >= http.StatusInternalServerError && attempt+1 < attempts {
				_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
				_ = response.Body.Close()
				if err := waitExternalRetry(original, attempt); err != nil {
					return nil, err
				}
				continue
			}
			return response, nil
		}
		lastErr = err
		if attempt+1 >= attempts {
			break
		}
		if err := waitExternalRetry(original, attempt); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func requestForAttempt(original *http.Request, attempt int) (*http.Request, error) {
	if attempt == 0 {
		return original, nil
	}
	request := original.Clone(original.Context())
	request.Header = original.Header.Clone()
	if original.Body != nil {
		if original.GetBody == nil {
			return nil, errors.New("external request body is not replayable")
		}
		body, err := original.GetBody()
		if err != nil {
			return nil, err
		}
		request.Body = body
	}
	return request, nil
}

func retryableExternalMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

func waitExternalRetry(request *http.Request, attempt int) error {
	delay := time.Duration(attempt+1) * 100 * time.Millisecond
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-request.Context().Done():
		return request.Context().Err()
	case <-timer.C:
		return nil
	}
}

func decodeLimitedJSON(reader io.Reader, target any, maxBytes int64) error {
	body, err := readLimitedBody(reader, maxBytes)
	if err != nil {
		return err
	}
	if err := rejectDuplicateJSONKeys(body); err != nil {
		return err
	}
	return json.Unmarshal(body, target)
}

func readLimitedBody(reader io.Reader, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = maxExternalResponseBodyBytes
	}
	body, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > maxBytes {
		return nil, fmt.Errorf("external response body exceeds %d bytes", maxBytes)
	}
	return body, nil
}
