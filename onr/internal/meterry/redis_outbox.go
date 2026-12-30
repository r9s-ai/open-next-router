package meterry

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/r9s-ai/open-next-router/pkg/controlplane"
)

// redisOutbox implements eventOutbox using Redis Streams via the controlplane client.
// controlPlane must be non-nil.
type redisOutbox struct {
	controlPlane *controlplane.Client
}

// append JSON-encodes event and enqueues it onto the Redis billing stream.
// o must be non-nil.
func (o *redisOutbox) append(event Event) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = o.controlPlane.EnqueueBillingEvent(context.Background(), raw)
	return err
}

// first claims one pending message from the Redis billing stream.
// It first tries AutoClaim (reclaiming stale messages), then ReadPending, then a blocking read.
// Returns io.EOF when no messages are available. o must be non-nil.
func (o *redisOutbox) first() (Event, string, error) {
	messages, err := o.controlPlane.AutoClaimBilling(context.Background(), time.Second, 1)
	if err == nil && len(messages) == 0 {
		messages, err = o.controlPlane.ReadPendingBilling(context.Background(), 1)
	}
	if err == nil && len(messages) == 0 {
		messages, err = o.controlPlane.ReadBilling(context.Background(), 1, time.Second)
	}
	if err != nil {
		return Event{}, "", err
	}
	if len(messages) == 0 {
		return Event{}, "", io.EOF
	}
	var event Event
	if err := json.Unmarshal([]byte(messages[0].Values["payload"]), &event); err != nil {
		return Event{}, messages[0].ID, err
	}
	return event, messages[0].ID, nil
}

// ack acknowledges the Redis stream message identified by token (the stream entry ID).
// token must be non-empty; it is used verbatim. o must be non-nil.
func (o *redisOutbox) ack(token string) error {
	return o.controlPlane.AckBilling(context.Background(), token)
}

// fail increments the delivery-attempt counter for the message identified by token.
// When the attempt count reaches BillingMaxAttempts the event is moved to the dead-letter stream.
// token must be the stream entry ID returned by first; event is the payload to dead-letter.
// o must be non-nil.
func (o *redisOutbox) fail(token string, event Event) error {
	attempts, err := o.controlPlane.IncrementBillingAttempt(context.Background(), token)
	if err != nil {
		return err
	}
	if attempts < int64(o.controlPlane.BillingMaxAttempts()) {
		return nil
	}
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	return o.controlPlane.DeadLetterBilling(context.Background(), token, raw)
}
