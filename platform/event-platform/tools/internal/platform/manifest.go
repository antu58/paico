package platform

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
)

type Principal struct {
	Name        string `json:"name"`
	PasswordEnv string `json:"password_env"`
}
type Stream struct {
	Name                   string   `json:"name"`
	Subjects               []string `json:"subjects"`
	MaxAgeSeconds          int64    `json:"max_age_seconds"`
	MaxBytes               int64    `json:"max_bytes"`
	MaxMessageBytes        int32    `json:"max_message_bytes"`
	Replicas               int      `json:"replicas"`
	DuplicateWindowSeconds int64    `json:"duplicate_window_seconds"`
}
type Consumer struct {
	Name           string  `json:"name"`
	Stream         string  `json:"stream"`
	FilterSubject  string  `json:"filter_subject"`
	AckWaitSeconds int64   `json:"ack_wait_seconds"`
	MaxAckPending  int     `json:"max_ack_pending"`
	MaxDeliver     int     `json:"max_deliver"`
	BackoffSeconds []int64 `json:"backoff_seconds"`
}
type Service struct {
	Principal
	Publish []string   `json:"publish"`
	Consume []Consumer `json:"consume"`
}
type TLS struct {
	CertFile string `json:"cert_file"`
	KeyFile  string `json:"key_file"`
	CAFile   string `json:"ca_file,omitempty"`
	Verify   bool   `json:"verify,omitempty"`
}
type Manifest struct {
	Version        int       `json:"version"`
	Namespace      string    `json:"namespace"`
	Port           int       `json:"port"`
	MonitorPort    int       `json:"monitor_port"`
	StoreDir       string    `json:"store_dir"`
	MaxFileBytes   int64     `json:"max_file_bytes"`
	MaxMemoryBytes int64     `json:"max_memory_bytes"`
	TLS            *TLS      `json:"tls,omitempty"`
	Admin          Principal `json:"admin"`
	Streams        []Stream  `json:"streams"`
	Services       []Service `json:"services"`
}

func Load(path string) (Manifest, error) {
	var m Manifest
	f, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	if err = d.Decode(&m); err != nil {
		return m, err
	}
	var extra any
	if err = d.Decode(&extra); err != io.EOF {
		return m, fmt.Errorf("manifest must contain one JSON object")
	}
	return m, m.Validate()
}

var namePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
var envPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func validSubject(s string, wildcard bool) bool {
	parts := strings.Split(s, ".")
	for i, p := range parts {
		if wildcard && (p == "*" || p == ">" && i == len(parts)-1) {
			continue
		}
		if !tokenPattern.MatchString(p) {
			return false
		}
	}
	return len(parts) > 0
}

// contains reports whether every subject selected by child is in parent.
func contains(parent, child string) bool {
	p, c := strings.Split(parent, "."), strings.Split(child, ".")
	for i, token := range p {
		if i >= len(c) {
			return false
		}
		if token == ">" {
			return true
		}
		if c[i] == ">" || token != "*" && token != c[i] {
			return false
		}
	}
	return len(p) == len(c)
}
func overlaps(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] == ">" || y[i] == ">" {
			return true
		}
		if x[i] != "*" && y[i] != "*" && x[i] != y[i] {
			return false
		}
	}
	return len(x) == len(y)
}

func (m Manifest) Validate() error {
	if m.Version != 1 || !validSubject(m.Namespace, false) || m.Port < 1 || m.Port > 65535 || m.MonitorPort < 1 || m.MonitorPort > 65535 || m.Port == m.MonitorPort || !strings.HasPrefix(m.StoreDir, "/") || m.MaxFileBytes <= 0 || m.MaxMemoryBytes <= 0 {
		return fmt.Errorf("invalid version, namespace or broker limits")
	}
	if m.TLS != nil && (m.TLS.CertFile == "" || m.TLS.KeyFile == "" || m.TLS.Verify && m.TLS.CAFile == "") {
		return fmt.Errorf("TLS requires certificate/key and a CA for client verification")
	}
	principals, envs := map[string]bool{}, map[string]bool{}
	principal := func(p Principal) error {
		if !namePattern.MatchString(p.Name) || !envPattern.MatchString(p.PasswordEnv) || principals[p.Name] || envs[p.PasswordEnv] {
			return fmt.Errorf("invalid or duplicate principal/credential reference: %s", p.Name)
		}
		principals[p.Name] = true
		envs[p.PasswordEnv] = true
		return nil
	}
	if err := principal(m.Admin); err != nil {
		return err
	}
	streams := map[string]Stream{}
	var subjects []string
	var total int64
	for _, s := range m.Streams {
		if !namePattern.MatchString(s.Name) || streams[s.Name].Name != "" || len(s.Subjects) == 0 || s.MaxAgeSeconds < 1 || s.MaxAgeSeconds > 315360000 || s.MaxBytes <= 0 || s.MaxBytes > m.MaxFileBytes-total || s.MaxMessageBytes < 1 || int64(s.MaxMessageBytes) > s.MaxBytes || (s.Replicas != 1 && s.Replicas != 3 && s.Replicas != 5) || s.DuplicateWindowSeconds < 1 || s.DuplicateWindowSeconds > s.MaxAgeSeconds {
			return fmt.Errorf("invalid stream or capacity: %s", s.Name)
		}
		for _, subject := range s.Subjects {
			if !validSubject(subject, true) || !contains(m.Namespace+".>", subject) {
				return fmt.Errorf("stream subject outside namespace: %s", subject)
			}
			for _, old := range subjects {
				if overlaps(old, subject) {
					return fmt.Errorf("overlapping stream subjects: %s / %s", old, subject)
				}
			}
			subjects = append(subjects, subject)
		}
		streams[s.Name] = s
		total += s.MaxBytes
	}
	if len(streams) == 0 {
		return fmt.Errorf("at least one bounded stream is required")
	}
	consumers := map[string]bool{}
	for _, service := range m.Services {
		if err := principal(service.Principal); err != nil {
			return err
		}
		for _, subject := range service.Publish {
			covered := false
			for _, p := range subjects {
				covered = covered || contains(p, subject)
			}
			if !validSubject(subject, true) || !covered {
				return fmt.Errorf("unpersisted or invalid publish subject for %s", service.Name)
			}
		}
		for _, c := range service.Consume {
			key := c.Stream + "/" + c.Name
			s, exists := streams[c.Stream]
			if !exists || !namePattern.MatchString(c.Name) || consumers[key] || !validSubject(c.FilterSubject, true) || c.AckWaitSeconds < 1 || c.AckWaitSeconds > 86400 || c.MaxAckPending < 1 || c.MaxAckPending > 100000 || c.MaxDeliver < 1 || len(c.BackoffSeconds) > c.MaxDeliver {
				return fmt.Errorf("invalid or duplicate consumer: %s", key)
			}
			covered := false
			for _, p := range s.Subjects {
				covered = covered || contains(p, c.FilterSubject)
			}
			if !covered {
				return fmt.Errorf("consumer filter outside stream: %s", key)
			}
			for i, delay := range c.BackoffSeconds {
				if delay < 1 || delay > 86400 || i > 0 && delay < c.BackoffSeconds[i-1] {
					return fmt.Errorf("invalid backoff: %s", key)
				}
			}
			if len(c.BackoffSeconds) > 0 && c.BackoffSeconds[0] != c.AckWaitSeconds {
				return fmt.Errorf("first backoff must equal ack_wait_seconds: %s", key)
			}
			consumers[key] = true
		}
	}
	return nil
}

func (s Stream) Config() nats.StreamConfig {
	return nats.StreamConfig{Name: s.Name, Subjects: s.Subjects, Retention: nats.LimitsPolicy, Storage: nats.FileStorage, Discard: nats.DiscardOld, MaxAge: time.Duration(s.MaxAgeSeconds) * time.Second, MaxBytes: s.MaxBytes, MaxMsgSize: s.MaxMessageBytes, Replicas: s.Replicas, Duplicates: time.Duration(s.DuplicateWindowSeconds) * time.Second}
}
func (c Consumer) Config() nats.ConsumerConfig {
	backoff := []time.Duration{}
	for _, d := range c.BackoffSeconds {
		backoff = append(backoff, time.Duration(d)*time.Second)
	}
	return nats.ConsumerConfig{Durable: c.Name, FilterSubject: c.FilterSubject, AckPolicy: nats.AckExplicitPolicy, DeliverPolicy: nats.DeliverAllPolicy, AckWait: time.Duration(c.AckWaitSeconds) * time.Second, MaxAckPending: c.MaxAckPending, MaxDeliver: c.MaxDeliver, BackOff: backoff, ReplayPolicy: nats.ReplayInstantPolicy}
}
