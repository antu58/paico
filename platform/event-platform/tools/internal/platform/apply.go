package platform

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/nats-io/nats.go"
)

type operation struct {
	label string
	run   func() error
}

// Apply preflights every existing resource before mutating anything. Resources
// absent from the manifest are left intact. No delete, purge or cursor reset.
func Apply(ctx context.Context, js nats.JetStreamContext, m Manifest, update bool) ([]string, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	var ops []operation
	for _, s := range m.Streams {
		wanted := s.Config()
		info, err := js.StreamInfo(s.Name, nats.Context(ctx))
		if errors.Is(err, nats.ErrStreamNotFound) {
			ops = append(ops, operation{"create stream " + s.Name, func() error { _, e := js.AddStream(&wanted, nats.Context(ctx)); return e }})
		} else if err != nil {
			return nil, fmt.Errorf("read stream %s: %w", s.Name, err)
		} else if !sameStream(info.Config, wanted) {
			old := info.Config
			if old.Storage != wanted.Storage || old.Retention != wanted.Retention || old.Discard != wanted.Discard || old.Sealed || old.Mirror != nil || len(old.Sources) > 0 || old.SubjectTransform != nil || old.RePublish != nil {
				return nil, fmt.Errorf("incompatible stream %s; explicit migration required", s.Name)
			}
			for _, subject := range old.Subjects {
				if !slices.Contains(wanted.Subjects, subject) {
					return nil, fmt.Errorf("removing stream subjects requires explicit migration: %s", s.Name)
				}
			}
			if !update {
				return nil, fmt.Errorf("stream %s differs; inspect changes before applying --update", s.Name)
			}
			if info.State.Bytes > uint64(wanted.MaxBytes) {
				return nil, fmt.Errorf("stream %s already exceeds requested capacity", s.Name)
			}
			// Keep unrelated server options; change only fields owned by this manifest.
			old.Subjects = wanted.Subjects
			old.MaxAge = wanted.MaxAge
			old.MaxBytes = wanted.MaxBytes
			old.MaxMsgSize = wanted.MaxMsgSize
			old.Replicas = wanted.Replicas
			old.Duplicates = wanted.Duplicates
			ops = append(ops, operation{"update stream " + s.Name, func() error { _, e := js.UpdateStream(&old, nats.Context(ctx)); return e }})
		}
	}
	for _, s := range m.Services {
		for _, c := range s.Consume {
			wanted := c.Config()
			info, err := js.ConsumerInfo(c.Stream, c.Name, nats.Context(ctx))
			if errors.Is(err, nats.ErrConsumerNotFound) || errors.Is(err, nats.ErrStreamNotFound) {
				ops = append(ops, operation{"create consumer " + c.Stream + "/" + c.Name, func() error { _, e := js.AddConsumer(c.Stream, &wanted, nats.Context(ctx)); return e }})
			} else if err != nil {
				return nil, fmt.Errorf("read consumer %s: %w", c.Name, err)
			} else if !sameConsumer(info.Config, wanted) {
				old := info.Config
				if old.FilterSubject != wanted.FilterSubject || len(old.FilterSubjects) > 0 || old.AckPolicy != wanted.AckPolicy || old.DeliverPolicy != wanted.DeliverPolicy || old.DeliverSubject != "" || old.ReplayPolicy != wanted.ReplayPolicy {
					return nil, fmt.Errorf("consumer %s has a different delivery contract; use a new durable", c.Name)
				}
				if !update {
					return nil, fmt.Errorf("consumer %s differs; inspect changes before applying --update", c.Name)
				}
				old.AckWait = wanted.AckWait
				old.MaxDeliver = wanted.MaxDeliver
				old.MaxAckPending = wanted.MaxAckPending
				old.BackOff = wanted.BackOff
				ops = append(ops, operation{"update consumer " + c.Stream + "/" + c.Name, func() error { _, e := js.UpdateConsumer(c.Stream, &old, nats.Context(ctx)); return e }})
			}
		}
	}
	result := []string{}
	for _, op := range ops {
		if err := op.run(); err != nil {
			return result, fmt.Errorf("%s: %w", op.label, err)
		}
		result = append(result, op.label)
	}
	return result, nil
}
func sameStream(a, b nats.StreamConfig) bool {
	x, y := slices.Clone(a.Subjects), slices.Clone(b.Subjects)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y) && a.Storage == b.Storage && a.Retention == b.Retention && a.Discard == b.Discard && a.MaxAge == b.MaxAge && a.MaxBytes == b.MaxBytes && a.MaxMsgSize == b.MaxMsgSize && a.Replicas == b.Replicas && a.Duplicates == b.Duplicates && !a.Sealed && a.Mirror == nil && len(a.Sources) == 0 && a.SubjectTransform == nil && a.RePublish == nil
}
func sameConsumer(a, b nats.ConsumerConfig) bool {
	return a.Durable == b.Durable && a.FilterSubject == b.FilterSubject && len(a.FilterSubjects) == 0 && a.DeliverSubject == "" && a.AckPolicy == b.AckPolicy && a.DeliverPolicy == b.DeliverPolicy && a.ReplayPolicy == b.ReplayPolicy && a.AckWait == b.AckWait && a.MaxAckPending == b.MaxAckPending && a.MaxDeliver == b.MaxDeliver && slices.Equal(a.BackOff, b.BackOff)
}
