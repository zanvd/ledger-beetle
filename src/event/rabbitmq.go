package event

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const dialTimeout = 5 * time.Second

// ErrPublisherClosed reports an attempt to use a publisher that has been shut down.
var ErrPublisherClosed = errors.New("event: RabbitMQ publisher is closed")

type rmqChannel interface {
	PublishWithContext(ctx context.Context, exchange, key string, mandatory, immediate bool, msg amqp.Publishing) error
	QueueDeclare(name string, durable, autoDelete, exclusive, noWait bool, args amqp.Table) (amqp.Queue, error)
	Close() error
}

type rmqConnection interface {
	Close() error
}

// dialFunc opens a fresh connection/channel pair. It's a field on RabbitMQ so
// tests can substitute a dialer that never touches a real broker.
type dialFunc func(url string) (rmqConnection, rmqChannel, error)

type RabbitMQ struct {
	url    string
	queues []string
	dial   dialFunc
	logger *slog.Logger

	// mu guards conn and channel, and is deliberately held across the dial in
	// connect. A healthy publish only takes it to read channel, so
	// contention is confined to the failure path — where serializing dials is
	// the wanted behavior anyway: it collapses a herd of publishers failing
	// on one dead session into a single connect, bounds how fast a down
	// broker is retried, and orders every connect against Close so neither
	// can adopt nor leak the other's session.
	mu      sync.Mutex
	conn    rmqConnection
	channel rmqChannel

	// closed is atomic rather than guarded by mu so that Close can latch it
	// without first waiting for the lock. A dial holds mu for as long as it
	// runs, so a mu-guarded flag would leave Close queued behind every
	// publisher already waiting to dial, each of which would still see an
	// unset flag on its turn and dial in turn. Latching first collapses that
	// to a single dial.
	closed atomic.Bool
}

func NewRabbitMQ(ctx context.Context, logger *slog.Logger, url string, queues []string) (*RabbitMQ, error) {
	r := &RabbitMQ{
		url:    url,
		queues: queues,
		dial:   dialAMQP,
		logger: logger,
	}

	attempt := 0
	if err := retryWithJitter(ctx, defaultConnectMaxAttempts, defaultConnectInitialDelay, defaultConnectMaxDelay, func() error {
		attempt++
		if _, err := r.connect(nil); err != nil {
			logger.WarnContext(ctx, "failed to connect to RabbitMQ, retrying", "attempt", attempt, "error", err)
			return err
		}
		return nil
	}); err != nil {
		return nil, err
	}

	logger.DebugContext(ctx, "connected to RabbitMQ", "url", url, "queues", queues)
	return r, nil
}

// Publish routes payload to a queue named dest via the default exchange.
// dest must already have been declared at setup (see NewRabbitMQ).
func (r *RabbitMQ) Publish(ctx context.Context, dest string, payload []byte) error {
	// Fail fast on a closed publisher.
	if _, err := r.session(); err != nil {
		return err
	}

	attempt := 0
	if err := retryWithJitter(ctx, defaultPublishMaxAttempts, defaultPublishInitialDelay, defaultPublishMaxDelay, func() error {
		attempt++

		ch, err := r.ensureChannel()
		if err != nil {
			r.logger.WarnContext(ctx, "no usable RabbitMQ channel to publish on", "queue", dest, "attempt", attempt, "error", err)
			return err
		}

		err = r.publishOn(ctx, ch, dest, payload)
		if err == nil {
			return nil
		}
		r.logger.WarnContext(ctx, "failed to publish RabbitMQ message, retrying", "queue", dest, "attempt", attempt, "error", err)
		if !isConnectionError(err) {
			return err
		}

		// The session died under this attempt. Retry publish on successful reconnect.
		freshCh, reErr := r.connect(ch)
		if reErr != nil {
			r.logger.WarnContext(ctx, "failed to connect to RabbitMQ", "queue", dest, "attempt", attempt, "error", reErr)
			return err
		}
		if err := r.publishOn(ctx, freshCh, dest, payload); err != nil {
			r.logger.WarnContext(ctx, "failed to publish RabbitMQ message on the reconnected channel", "queue", dest, "attempt", attempt, "error", err)
			return err
		}

		return nil
	}); err != nil {
		r.logger.ErrorContext(ctx, "failed to publish RabbitMQ message", "queue", dest, "error", err)
		return err
	}

	r.logger.DebugContext(ctx, "published RabbitMQ message", "queue", dest)
	return nil
}

// Close shuts the publisher down, closing the connection and channel it
// holds. Publishes that arrive afterward report ErrPublisherClosed.
//
// Close is idempotent; calls after the first return straight away, without
// waiting for the first to finish closing.
//
// It latches closed before taking mu, so publishers queued behind an in-flight
// dial bail out on their turn instead of each dialing in turn. That keeps the
// wait at one dial rather than one per queued publisher. Close then closes
// whatever that last dial adopted, if anything.
//
// The remaining dial is not bounded by dialTimeout: that covers only the TCP
// connect and the AMQP handshake, and amqp091 clears the deadline once the
// handshake completes (Connection.openComplete). The conn.Channel() and
// QueueDeclare RPCs that follow run under the heartbeat timeout instead —
// three missed 10s beats — so a dial against a broker that accepts the
// connection and then stops answering can hold mu for roughly 40s.
func (r *RabbitMQ) Close() error {
	if !r.closed.CompareAndSwap(false, true) {
		return nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.logger.Debug("closing RabbitMQ connection")
	return r.closeSession()
}

func (r *RabbitMQ) session() (rmqChannel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed.Load() {
		return nil, ErrPublisherClosed
	}
	return r.channel, nil
}

func (r *RabbitMQ) ensureChannel() (rmqChannel, error) {
	ch, err := r.session()
	if err != nil {
		return nil, err
	}
	if ch != nil {
		return ch, nil
	}
	return r.connect(nil)
}

// The closed check runs twice. The first, before mu, spares a caller that
// arrives during shutdown from blocking on a dial that is already doomed. The
// second, under mu, is the authoritative one: without it a caller that passed
// the first check could dial and adopt a session after Close had already torn
// the previous one down, leaking it.
//
// Note that the herd guard below only spares a redundant dial once some dial
// has succeeded. While the broker is unreachable r.channel stays nil, so every
// queued publisher dials in turn and an outage costs up to one dial per
// publish attempt. That amplification is a known, accepted trade-off: the
// publishes it slows down are ones with nowhere to go regardless.
func (r *RabbitMQ) connect(bad rmqChannel) (rmqChannel, error) {
	if r.closed.Load() {
		return nil, ErrPublisherClosed
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if r.closed.Load() {
		return nil, ErrPublisherClosed
	}
	if r.channel != nil && r.channel != bad {
		return r.channel, nil
	}

	// Close the dead session before dropping it. A channel-level failure can
	// leave the underlying connection alive, and leaking one socket and its
	// goroutines per connect would recreate, slowly, the wedge this
	// connect exists to fix.
	if err := r.closeSession(); err != nil {
		r.logger.Warn("failed to close the previous RabbitMQ session", "error", err)
	}

	conn, ch, err := r.dial(r.url)
	if err != nil {
		return nil, fmt.Errorf("error connecting to RabbitMQ: %w", err)
	}
	if err := declareQueues(ch, r.queues); err != nil {
		_ = ch.Close()
		_ = conn.Close()
		return nil, err
	}

	r.conn, r.channel = conn, ch
	r.logger.Debug("RabbitMQ connection established")
	return ch, nil
}

// closeSession closes and clears the connection/channel pair currently held,
// reporting the first error hit while still closing both. It must be called
// with mu held.
func (r *RabbitMQ) closeSession() error {
	conn, ch := r.conn, r.channel
	r.conn, r.channel = nil, nil

	var err error
	if ch != nil {
		if cerr := ch.Close(); cerr != nil {
			err = fmt.Errorf("error closing RabbitMQ channel: %w", cerr)
		}
	}
	if conn != nil {
		if cerr := conn.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("error closing RabbitMQ connection: %w", cerr)
		}
	}
	return err
}

func declareQueues(ch rmqChannel, queues []string) error {
	for _, q := range queues {
		if _, err := ch.QueueDeclare(q, true, false, false, false, nil); err != nil {
			return fmt.Errorf("error declaring RabbitMQ queue %q: %w", q, err)
		}
	}
	return nil
}

func (r *RabbitMQ) publishOn(ctx context.Context, ch rmqChannel, dest string, payload []byte) error {
	if err := ch.PublishWithContext(ctx, "", dest, false, false, amqp.Publishing{
		ContentType: "application/json",
		Body:        payload,
	}); err != nil {
		return fmt.Errorf("error publishing RabbitMQ message to queue %q: %w", dest, err)
	}
	return nil
}

// isConnectionError reports whether err means the session publishing ran on is
// gone, so that only a new connection can make progress.
//
// amqp.ErrClosed covers a channel or connection already known to be closed. A
// bare network error covers the drop happening mid-publish, which surfaces as
// the socket error before any later call observes the connection as closed.
//
// The caller's context expiring is explicitly not such an error, even though
// context.DeadlineExceeded satisfies net.Error. It says the caller gave up,
// not that the broker went away, so tearing down a healthy session over it would be wrong.
func isConnectionError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return false
	}

	var netErr net.Error
	return errors.Is(err, amqp.ErrClosed) || errors.As(err, &netErr)
}

func dialAMQP(url string) (rmqConnection, rmqChannel, error) {
	conn, err := amqp.DialConfig(url, amqp.Config{Dial: amqp.DefaultDial(dialTimeout)})
	if err != nil {
		return nil, nil, err
	}

	ch, err := conn.Channel()
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}

	return conn, ch, nil
}
