package main

import (
	"bytes"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/protocol"
)

// Owned by one authenticated connection, never written to disk. A snapshot
// takes only this small mutex, not the scheduler or subprocess locks.
type liveProgressStore struct {
	mu      sync.Mutex
	workers map[string]*protocol.WorkerLiveProgress
}

const maxWaitingProgress = 512

func (s *liveProgressStore) enqueue(id, engine string, position int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.workers == nil {
		s.workers = make(map[string]*protocol.WorkerLiveProgress)
	}
	p := s.workers[id]
	if p == nil {
		now := time.Now().UTC()
		p = &protocol.WorkerLiveProgress{WorkerID: id, Engine: engine, StartedAt: &now}
		s.workers[id] = p
	}
	p.QueuePosition = position
	s.phaseLocked(p, "queued", "等待设备执行槽位")
}

func (s *liveProgressStore) queuePositions(pending []queuedWorker) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, job := range pending {
		if p := s.workers[job.job.ID]; p != nil && p.Phase == "queued" {
			p.QueuePosition = i + 1
		}
	}
}

func (s *liveProgressStore) phaseLocked(p *protocol.WorkerLiveProgress, phase, activity string) {
	if p.Phase == phase && p.CurrentActivity == activity {
		return
	}
	p.Phase = phase
	if phase != "queued" {
		p.QueuePosition = 0
	}
	s.recordLocked(p, "status", activity, "")
}

func (s *liveProgressStore) phase(id, phase, activity string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.workers[id]; p != nil {
		s.phaseLocked(p, phase, redactProgressText(activity))
		if phase == "waiting_user" {
			// Suspended tasks may remain on a device indefinitely; once this
			// cache is full, prefer the most recent questions. Older ones
			// still have their authoritative pending_question in the DB.
			count := 0
			var oldest *protocol.WorkerLiveProgress
			for _, item := range s.workers {
				if item.Phase != "waiting_user" {
					continue
				}
				count++
				if oldest == nil || item.LastActivityAt.Before(*oldest.LastActivityAt) {
					oldest = item
				}
			}
			if count > maxWaitingProgress && oldest != nil {
				delete(s.workers, oldest.WorkerID)
			}
		}
	}
}

// A very fast subprocess can emit output before Start returns. Do not
// overwrite a newer activity in that case.
func (s *liveProgressStore) running(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.workers[id]; p != nil && p.Phase == "launch" {
		s.phaseLocked(p, "running", "执行器正在运行")
	}
}
func (s *liveProgressStore) remove(id string) {
	s.mu.Lock()
	delete(s.workers, id)
	s.mu.Unlock()
}

func (s *liveProgressStore) record(id, kind, activity, output string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.workers[id]; p != nil {
		if p.Phase == "launch" {
			p.Phase = "running"
		}
		s.recordLocked(p, kind, activity, output)
	}
}

func (s *liveProgressStore) recordLocked(p *protocol.WorkerLiveProgress, kind, activity, output string) {
	now := time.Now().UTC()
	p.LastActivityAt = &now
	if activity = protocol.BoundProgressText(strings.Join(strings.Fields(activity), " "), 320, false); activity != "" {
		p.CurrentActivity = strings.Clone(activity)
		p.RecentEvents = append(p.RecentEvents, protocol.WorkerProgressEvent{At: now, Type: kind, Summary: strings.Clone(protocol.BoundProgressText(activity, 160, false))})
		if len(p.RecentEvents) > protocol.MaxWorkerProgressEvents {
			copy(p.RecentEvents, p.RecentEvents[1:])
			p.RecentEvents = p.RecentEvents[:protocol.MaxWorkerProgressEvents]
		}
	}
	if output = protocol.BoundProgressText(output, protocol.MaxWorkerProgressTailBytes, true); output != "" {
		p.OutputTail = strings.Clone(protocol.BoundProgressText(p.OutputTail+"\n"+output, protocol.MaxWorkerProgressTailBytes, true))
	}
}

func (s *liveProgressStore) snapshot(id string) protocol.WorkerLiveProgress {
	s.mu.Lock()
	p := s.workers[id]
	result := protocol.WorkerLiveProgress{WorkerID: id, Phase: "not_found"}
	if p != nil {
		result = *p
		result.RecentEvents = append([]protocol.WorkerProgressEvent(nil), p.RecentEvents...)
	}
	s.mu.Unlock()
	now := time.Now()
	if result.StartedAt != nil {
		result.ElapsedSeconds = max(0, int64(now.Sub(*result.StartedAt)/time.Second))
	}
	if result.LastActivityAt != nil {
		result.IdleSeconds = max(0, int64(now.Sub(*result.LastActivityAt)/time.Second))
	}
	return protocol.BoundWorkerLiveProgress(result)
}

var progressURLCredential = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/\s@]+:[^/\s@]+@`)
var progressPEMStart = regexp.MustCompile(`-----BEGIN [^-\r\n]*PRIVATE KEY-----`)
var progressPEMEnd = regexp.MustCompile(`-----END [^-\r\n]*PRIVATE KEY-----`)

func redactProgressText(text string) string {
	text = privateKey.ReplaceAllString(text, "[redacted]")
	text = credentialField.ReplaceAllStringFunc(text, maskedField)
	text = credentialShape.ReplaceAllString(text, "[redacted]")
	return progressURLCredential.ReplaceAllString(text, "${1}[redacted]@")
}

// Each stream has its own PEM state so even multi-line keys cannot leak.
type progressObserver struct {
	injected        *devicesecrets.Matcher
	store           *liveProgressStore
	id              string
	redact          func(string) string
	paths           *cloudPathBoundary
	inPEM           bool
	partial         string
	droppingPartial bool
}

func (o *progressObserver) clean(text string) string {
	text = o.injected.Redact(text)
	if o.inPEM {
		if end := progressPEMEnd.FindStringIndex(text); end != nil {
			o.inPEM = false
			text = text[end[1]:]
		} else {
			return ""
		}
	}
	if loc := progressPEMStart.FindStringIndex(text); loc != nil && !progressPEMEnd.MatchString(text[loc[1]:]) {
		o.inPEM = true
	}
	// Clean paths before credentials and before the store bounds text.
	text = o.paths.clean(text)
	if o.redact != nil {
		text = o.redact(text)
	}
	return redactProgressText(text)
}

func (o *progressObserver) event(kind, activity, output string) {
	if o == nil {
		return
	}
	// Do not publish empty/whitespace output or raw JSON envelopes.
	if kind == "message" || kind == "output" {
		output = o.clean(output)
		activity = output
	} else {
		activity = o.clean(activity)
		output = o.clean(output)
	}
	if strings.TrimSpace(activity) == "" && strings.TrimSpace(output) == "" {
		return
	}
	o.store.record(o.id, kind, activity, output)
}

// Streaming assistant deltas can split a credential or path across JSON events.
// Only release complete lines (or an explicitly completed step) after
// redaction; partial fragments stay bounded and local.
func (o *progressObserver) delta(text string) {
	if o == nil || text == "" {
		return
	}
	o.store.touch(o.id, "正在生成回复")
	// A newline may be part of a credential. Hold secret-bearing deltas until
	// the step ends; oversized fragments never become live previews.
	if o.injected != nil {
		if len(o.partial)+len(text) > 16<<10 {
			o.droppingPartial = true
			o.partial = ""
		} else if !o.droppingPartial {
			o.partial += text
		}
		return
	}
	for len(text) > 0 {
		part, rest, lineEnd := strings.Cut(text, "\n")
		if !o.droppingPartial {
			if len(o.partial)+len(part) <= 16<<10 {
				o.partial += part
			} else {
				o.partial = ""
				o.droppingPartial = true
			}
		}
		if !lineEnd {
			return
		}
		o.finishDelta()
		text = rest
	}
}
func (o *progressObserver) finishDelta() {
	if o == nil {
		return
	}
	if !o.droppingPartial {
		o.event("message", "", o.partial)
	}
	o.resetDelta()
}
func (o *progressObserver) resetDelta() {
	if o == nil {
		return
	}
	o.partial = ""
	o.droppingPartial = false
}
func (s *liveProgressStore) touch(id, activity string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.workers[id]; p != nil {
		if p.Phase == "launch" {
			p.Phase = "running"
		}
		if activity != "" && p.CurrentActivity != activity {
			s.recordLocked(p, "status", activity, "")
		} else {
			now := time.Now().UTC()
			p.LastActivityAt = &now
		}
	}
}

func (o *progressObserver) markActivity() {
	if o != nil {
		o.store.touch(o.id, "")
	}
}

// stderr is diagnostic text, never a second source of structured results.
// Skip oversized lines rather than potentially cutting a credential in half.
type progressTextWriter struct {
	observer *progressObserver
	line     []byte
	dropping bool
}

func (w *progressTextWriter) Write(p []byte) (int, error) {
	n := len(p)
	if len(bytes.TrimSpace(p)) > 0 {
		w.observer.markActivity()
	}
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		if !w.dropping {
			if len(w.line)+len(chunk) <= 16<<10 {
				w.line = append(w.line, chunk...)
			} else {
				w.line = nil
				w.dropping = true
			}
		}
		if i < 0 {
			break
		}
		w.flush()
		p = p[i+1:]
	}
	return n, nil
}
func (w *progressTextWriter) flush() {
	if w.dropping {
		w.observer.event("status", "执行器产生较长诊断输出（已省略）", "")
	} else if len(w.line) > 0 {
		observeProgressText(w.observer, w.line)
	}
	w.line = w.line[:0]
	w.dropping = false
}
