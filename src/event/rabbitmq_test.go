package event

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

var rabbitmqTestLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

// errNetwork stands in for a connection dropping mid-publish, which reaches
// the publisher as a bare network error rather than as amqp.ErrClosed.
type errNetwork struct{}

func (errNetwork) Error() string   { return "network error" }
func (errNetwork) Timeout() bool   { return false }
func (errNetwork) Temporary() bool { return false }

type mockRMQChannel struct {
	queueDeclareMock func(name string) (amqp.Queue, error)
	publishMock      func(ctx context.Context, exchange, key string, mandatory, immediate bool, msg amqp.Publishing) error
	closeMock        func() error
}

func (c *mockRMQChannel) QueueDeclare(name string, _, _, _, _ bool, _ amqp.Table) (amqp.Queue, error) {
	if c.queueDeclareMock == nil {
		return amqp.Queue{Name: name}, nil
	}
	return c.queueDeclareMock(name)
}

func (c *mockRMQChannel) PublishWithContext(ctx context.Context, exchange, key string, mandatory, immediate bool, msg amqp.Publishing) error {
	return c.publishMock(ctx, exchange, key, mandatory, immediate, msg)
}

func (c *mockRMQChannel) Close() error {
	if c.closeMock == nil {
		return nil
	}
	return c.closeMock()
}

type mockRMQConnection struct {
	closeMock func() error
}

func (c *mockRMQConnection) Close() error {
	if c.closeMock == nil {
		return nil
	}
	return c.closeMock()
}

// newTestRabbitMQ builds a publisher holding no session. A nil dial
// fails the test if anything tries to connect.
func newTestRabbitMQ(t *testing.T, queues []string, dial dialFunc) *RabbitMQ {
	t.Helper()

	if dial == nil {
		dial = func(string) (rmqConnection, rmqChannel, error) {
			t.Error("dialed the broker, want no connection attempt")
			return nil, nil, errors.New("unexpected dial")
		}
	}

	return &RabbitMQ{
		url:    "amqp://test",
		queues: queues,
		dial:   dial,
		logger: rabbitmqTestLogger,
	}
}

// newConnectedRabbitMQ builds a publisher already holding conn and ch, as if
// its first dial had succeeded.
func newConnectedRabbitMQ(t *testing.T, conn rmqConnection, ch rmqChannel, dial dialFunc) *RabbitMQ {
	t.Helper()

	r := newTestRabbitMQ(t, nil, dial)
	r.conn, r.channel = conn, ch
	return r
}

// heldChannel is the channel the publisher currently holds, read under mu the
// way the publisher itself would.
func heldChannel(r *RabbitMQ) rmqChannel {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.channel
}

// fmtErrorf wraps err the way the publish path does, so the table below
// exercises errors.Is/As rather than plain equality.
func fmtErrorf(err error) error {
	return errors.Join(errors.New("error publishing RabbitMQ message"), err)
}

func TestIsConnectionError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"a closed channel or connection", amqp.ErrClosed, true},
		{"a wrapped closed channel", fmtErrorf(amqp.ErrClosed), true},
		{"a bare network error", errNetwork{}, true},
		{"a wrapped network error", fmtErrorf(errNetwork{}), true},
		{"an unrelated error", errors.New("publish error"), false},
		{"a channel-level exception", &amqp.Error{Code: 404, Reason: "NOT_FOUND"}, false},
		// The caller giving up says nothing about the broker, so none of
		// these may condemn the session. context.DeadlineExceeded needs the
		// explicit guard to stay out: it satisfies net.Error (see below).
		{"an expired caller deadline", context.DeadlineExceeded, false},
		{"a wrapped expired caller deadline", fmtErrorf(context.DeadlineExceeded), false},
		{"a canceled caller context", context.Canceled, false},
		{"a wrapped canceled caller context", fmtErrorf(context.Canceled), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isConnectionError(tt.err); got != tt.want {
				t.Errorf("got isConnectionError(%v) = %t, want %t", tt.err, got, tt.want)
			}
		})
	}

	// Pins down why the context cases above need guarding rather than
	// falling out of the net.Error check: context.DeadlineExceeded reports
	// itself as a network timeout, so without the guard an expiring caller
	// deadline would tear down a healthy connection.
	t.Run("an expired caller deadline poses as a network error", func(t *testing.T) {
		var netErr net.Error
		if !errors.As(context.DeadlineExceeded, &netErr) {
			t.Skip("context.DeadlineExceeded no longer satisfies net.Error; the guard in isConnectionError may be redundant")
		}
	})
}

func TestRabbitMQ_Publish(t *testing.T) {
	ctx := context.Background()

	t.Run("message is published to the given queue", func(t *testing.T) {
		var gotExchange, gotKey string
		var gotMsg amqp.Publishing
		ch := &mockRMQChannel{
			publishMock: func(_ context.Context, exchange, key string, _, _ bool, msg amqp.Publishing) error {
				gotExchange = exchange
				gotKey = key
				gotMsg = msg
				return nil
			},
		}
		r := newConnectedRabbitMQ(t, nil, ch, nil)

		if err := r.Publish(ctx, "account.create", []byte(`{"id":1}`)); err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if gotExchange != "" {
			t.Errorf("got exchange %q, want the default exchange", gotExchange)
		}
		if gotKey != "account.create" {
			t.Errorf("got routing key %q, want %q", gotKey, "account.create")
		}
		if string(gotMsg.Body) != `{"id":1}` {
			t.Errorf("got body %q, want %q", gotMsg.Body, `{"id":1}`)
		}
	})
	t.Run("a publish error is retried and eventually returned", func(t *testing.T) {
		calls := 0
		ch := &mockRMQChannel{
			publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
				calls++
				return errors.New("publish error")
			},
		}
		// A nil dial asserts the point of this case: an error that says
		// nothing about the connection must not tear down a healthy one.
		r := newConnectedRabbitMQ(t, nil, ch, nil)

		if err := r.Publish(ctx, "account.create", []byte(`{}`)); err == nil {
			t.Error("got nil error, want an error")
		}
		if calls != defaultPublishMaxAttempts {
			t.Errorf("got %d publish attempts, want %d", calls, defaultPublishMaxAttempts)
		}
		if heldChannel(r) != ch {
			t.Error("got the session replaced by an unrelated publish error, want it left alone")
		}
	})
	t.Run("a transient publish error is retried and recovers", func(t *testing.T) {
		calls := 0
		ch := &mockRMQChannel{
			publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
				calls++
				if calls < defaultPublishMaxAttempts {
					return errors.New("publish error")
				}
				return nil
			},
		}
		r := newConnectedRabbitMQ(t, nil, ch, nil)

		if err := r.Publish(ctx, "account.create", []byte(`{}`)); err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if calls != defaultPublishMaxAttempts {
			t.Errorf("got %d publish attempts, want %d", calls, defaultPublishMaxAttempts)
		}
	})
	t.Run("a dead session is replaced and the publish recovers", func(t *testing.T) {
		for _, tt := range []struct {
			name string
			err  error
		}{
			{"a closed channel", amqp.ErrClosed},
			{"a connection dropped mid-publish", errNetwork{}},
		} {
			t.Run(tt.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					var deadCalls, freshCalls, dials atomic.Int64
					fresh := &mockRMQChannel{
						publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
							freshCalls.Add(1)
							return nil
						},
					}
					dead := &mockRMQChannel{
						publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
							deadCalls.Add(1)
							return tt.err
						},
					}
					r := newConnectedRabbitMQ(t, &mockRMQConnection{}, dead, func(string) (rmqConnection, rmqChannel, error) {
						dials.Add(1)
						return &mockRMQConnection{}, fresh, nil
					})

					if err := r.Publish(ctx, "account.create", []byte(`{}`)); err != nil {
						t.Fatalf("got %v error, want nil error", err)
					}
					if got := dials.Load(); got != 1 {
						t.Errorf("got %d dials, want 1", got)
					}
					if got := deadCalls.Load(); got != 1 {
						t.Errorf("got %d publishes on the dead channel, want 1", got)
					}
					if got := freshCalls.Load(); got != 1 {
						t.Errorf("got %d publishes on the reconnected channel, want 1", got)
					}
				})
			})
		}
	})
	t.Run("a failed connect is retried by the attempts that follow", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var dials atomic.Int64
			published := false
			fresh := &mockRMQChannel{
				publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
					published = true
					return nil
				},
			}
			dead := &mockRMQChannel{
				publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
					return amqp.ErrClosed
				},
			}
			// The broker stays down for the first connect and comes back
			// for the second, so recovering needs the whole retry budget.
			r := newConnectedRabbitMQ(t, &mockRMQConnection{}, dead, func(string) (rmqConnection, rmqChannel, error) {
				if dials.Add(1) == 1 {
					return nil, nil, errors.New("dial error")
				}
				return &mockRMQConnection{}, fresh, nil
			})

			if err := r.Publish(ctx, "account.create", []byte(`{}`)); err != nil {
				t.Fatalf("got %v error, want nil error", err)
			}
			if got := dials.Load(); got != 2 {
				t.Errorf("got %d dials, want 2", got)
			}
			if !published {
				t.Error("want the message published once the broker came back")
			}
		})
	})
	t.Run("a connect on the last attempt still gets a publish try", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var deadCalls, freshCalls, dials atomic.Int64
			fresh := &mockRMQChannel{
				publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
					freshCalls.Add(1)
					return nil
				},
			}
			dead := &mockRMQChannel{
				publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
					if deadCalls.Add(1) < int64(defaultPublishMaxAttempts) {
						return errors.New("publish error")
					}
					return amqp.ErrClosed
				},
			}
			r := newConnectedRabbitMQ(t, &mockRMQConnection{}, dead, func(string) (rmqConnection, rmqChannel, error) {
				dials.Add(1)
				return &mockRMQConnection{}, fresh, nil
			})

			if err := r.Publish(ctx, "account.create", []byte(`{}`)); err != nil {
				t.Fatalf("got %v error, want nil error", err)
			}
			if got := deadCalls.Load(); got != int64(defaultPublishMaxAttempts) {
				t.Errorf("got %d publishes on the dead channel, want %d", got, defaultPublishMaxAttempts)
			}
			if got := dials.Load(); got != 1 {
				t.Errorf("got %d dials, want 1", got)
			}
			if got := freshCalls.Load(); got != 1 {
				t.Errorf("got %d publishes on the reconnected channel, want 1", got)
			}
		})
	})
	t.Run("a failed connect on the last attempt gets no publish try", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var deadCalls, dials atomic.Int64
			dead := &mockRMQChannel{
				publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
					if deadCalls.Add(1) < int64(defaultPublishMaxAttempts) {
						return errors.New("publish error")
					}
					return amqp.ErrClosed
				},
			}
			r := newConnectedRabbitMQ(t, &mockRMQConnection{}, dead, func(string) (rmqConnection, rmqChannel, error) {
				dials.Add(1)
				return nil, nil, errors.New("dial error")
			})

			if err := r.Publish(ctx, "account.create", []byte(`{}`)); err == nil {
				t.Error("got nil error, want an error")
			}
			if got := dials.Load(); got != 1 {
				t.Errorf("got %d dials, want 1", got)
			}
			if got := deadCalls.Load(); got != int64(defaultPublishMaxAttempts) {
				t.Errorf("got %d publishes on the dead channel, want %d", got, defaultPublishMaxAttempts)
			}
		})
	})
	t.Run("a publisher holding no session dials one", func(t *testing.T) {
		var dials atomic.Int64
		published := false
		ch := &mockRMQChannel{
			publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
				published = true
				return nil
			},
		}
		r := newTestRabbitMQ(t, []string{"account.create"}, func(string) (rmqConnection, rmqChannel, error) {
			dials.Add(1)
			return &mockRMQConnection{}, ch, nil
		})

		if err := r.Publish(ctx, "account.create", []byte(`{}`)); err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if got := dials.Load(); got != 1 {
			t.Errorf("got %d dials, want 1", got)
		}
		if !published {
			t.Error("want the message published on the newly dialed session")
		}
	})
	t.Run("a publish that can never connect gives up after its retry budget", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var dials atomic.Int64
			r := newTestRabbitMQ(t, nil, func(string) (rmqConnection, rmqChannel, error) {
				dials.Add(1)
				return nil, nil, errors.New("dial error")
			})

			err := r.Publish(ctx, "account.create", []byte(`{}`))
			if err == nil {
				t.Error("got nil error, want an error")
			}
			if errors.Is(err, ErrPublisherClosed) {
				t.Error("got ErrPublisherClosed for an unreachable broker, want a transient error")
			}
			if got := dials.Load(); got != int64(defaultPublishMaxAttempts) {
				t.Errorf("got %d dials, want %d", got, defaultPublishMaxAttempts)
			}
		})
	})
	t.Run("concurrent publishes on one dead channel trigger a single connect", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			const publishers = 8

			var dials, freshCalls atomic.Int64
			// Hold every publisher inside the dead channel until they have
			// all failed, so they race into the connect together.
			arrived := make(chan struct{}, publishers)
			release := make(chan struct{})
			fresh := &mockRMQChannel{
				publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
					freshCalls.Add(1)
					return nil
				},
			}
			dead := &mockRMQChannel{
				publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
					arrived <- struct{}{}
					<-release
					return amqp.ErrClosed
				},
			}
			r := newConnectedRabbitMQ(t, &mockRMQConnection{}, dead, func(string) (rmqConnection, rmqChannel, error) {
				dials.Add(1)
				return &mockRMQConnection{}, fresh, nil
			})

			var wg sync.WaitGroup
			errs := make(chan error, publishers)
			for range publishers {
				wg.Add(1)
				go func() {
					defer wg.Done()
					errs <- r.Publish(ctx, "account.create", []byte(`{}`))
				}()
			}

			for range publishers {
				<-arrived
			}
			close(release)
			wg.Wait()
			close(errs)

			for err := range errs {
				if err != nil {
					t.Errorf("got %v error, want nil error", err)
				}
			}
			if got := dials.Load(); got != 1 {
				t.Errorf("got %d dials for %d concurrent publishers, want exactly 1", got, publishers)
			}
			if got := freshCalls.Load(); got != publishers {
				t.Errorf("got %d publishes on the reconnected channel, want %d", got, publishers)
			}
		})
	})
	t.Run("publishing after Close reports the publisher closed", func(t *testing.T) {
		ch := &mockRMQChannel{
			publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
				t.Error("published after Close, want no publish")
				return nil
			},
		}
		r := newConnectedRabbitMQ(t, &mockRMQConnection{}, ch, nil)

		if err := r.Close(); err != nil {
			t.Fatalf("got %v error closing, want nil error", err)
		}
		if err := r.Publish(ctx, "account.create", []byte(`{}`)); !errors.Is(err, ErrPublisherClosed) {
			t.Errorf("got %v, want it to wrap ErrPublisherClosed", err)
		}
	})
	t.Run("Close racing a reconnect after a dead publish reports the publisher closed", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var r *RabbitMQ
			calls := 0
			dead := &mockRMQChannel{
				publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
					calls++
					// Simulate Close landing the instant this publish
					// discovers the session is dead, before the reconnect
					// it triggers gets a chance to run.
					if err := r.Close(); err != nil {
						t.Errorf("got %v error closing, want nil error", err)
					}
					return amqp.ErrClosed
				},
			}
			r = newConnectedRabbitMQ(t, &mockRMQConnection{}, dead, func(string) (rmqConnection, rmqChannel, error) {
				t.Error("dialed after the publisher closed, want no dial")
				return nil, nil, errors.New("unexpected dial")
			})

			start := time.Now()
			if err := r.Publish(ctx, "account.create", []byte(`{}`)); !errors.Is(err, ErrPublisherClosed) {
				t.Errorf("got %v, want it to wrap ErrPublisherClosed", err)
			}
			if calls != 1 {
				t.Errorf("got %d publish attempts, want 1", calls)
			}
			// A second attempt would have burned a jittered backoff first;
			// seeing none confirms the reconnect's ErrPublisherClosed itself
			// stopped the retry loop, rather than the loop falling through to
			// a second attempt that catches the same error one call later.
			if elapsed := time.Since(start); elapsed != 0 {
				t.Errorf("got %v elapsed, want 0: the retry loop kept going instead of failing fast on the reconnect's ErrPublisherClosed", elapsed)
			}
		})
	})
	t.Run("closing while publishes are in flight is safe", func(t *testing.T) {
		const publishers = 8

		ch := &mockRMQChannel{
			publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
				return nil
			},
		}
		r := newConnectedRabbitMQ(t, &mockRMQConnection{}, ch, func(string) (rmqConnection, rmqChannel, error) {
			return &mockRMQConnection{}, ch, nil
		})

		var wg sync.WaitGroup
		errs := make(chan error, publishers)
		for range publishers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs <- r.Publish(ctx, "account.create", []byte(`{}`))
			}()
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = r.Close()
		}()
		wg.Wait()
		close(errs)

		// Every publish either made it onto a live session or was refused
		// because the publisher had already shut down; nothing else.
		for err := range errs {
			if err != nil && !errors.Is(err, ErrPublisherClosed) {
				t.Errorf("got %v error, want nil or ErrPublisherClosed", err)
			}
		}
	})
}

func TestRabbitMQ_connect(t *testing.T) {
	t.Run("every queue is re-declared on connect", func(t *testing.T) {
		var declared []string
		ch := &mockRMQChannel{
			queueDeclareMock: func(name string) (amqp.Queue, error) {
				declared = append(declared, name)
				return amqp.Queue{Name: name}, nil
			},
		}
		queues := []string{"account.create", "transfer.create"}
		r := newTestRabbitMQ(t, queues, func(string) (rmqConnection, rmqChannel, error) {
			return &mockRMQConnection{}, ch, nil
		})

		got, err := r.connect(nil)
		if err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if got != ch {
			t.Error("want the dialed channel returned")
		}
		if !slices.Equal(declared, queues) {
			t.Errorf("got declared queues %v, want %v", declared, queues)
		}
	})
	t.Run("the dead session is closed before being replaced", func(t *testing.T) {
		deadChClosed, deadConnClosed := false, false
		dead := &mockRMQChannel{closeMock: func() error { deadChClosed = true; return nil }}
		deadConn := &mockRMQConnection{closeMock: func() error { deadConnClosed = true; return nil }}
		fresh := &mockRMQChannel{}
		r := newConnectedRabbitMQ(t, deadConn, dead, func(string) (rmqConnection, rmqChannel, error) {
			return &mockRMQConnection{}, fresh, nil
		})

		got, err := r.connect(dead)
		if err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if got != fresh || heldChannel(r) != fresh {
			t.Error("want the fresh channel adopted and returned")
		}
		if !deadChClosed || !deadConnClosed {
			t.Errorf("got dead channel closed %t and dead connection closed %t, want both closed", deadChClosed, deadConnClosed)
		}
	})
	t.Run("a session already replaced by another caller is adopted, not redialed", func(t *testing.T) {
		// A nil dial fails the test if this dials at all.
		live := &mockRMQChannel{}
		r := newConnectedRabbitMQ(t, &mockRMQConnection{}, live, nil)

		// dead is the channel a slow publisher was still using when someone
		// else swapped in live; it must not condemn the replacement.
		dead := &mockRMQChannel{}
		got, err := r.connect(dead)
		if err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if got != live || heldChannel(r) != live {
			t.Error("want the live session kept and returned")
		}
	})
	t.Run("a caller wanting any session adopts the one already held", func(t *testing.T) {
		// A nil dial fails the test if this dials at all.
		live := &mockRMQChannel{}
		r := newConnectedRabbitMQ(t, &mockRMQConnection{}, live, nil)

		got, err := r.connect(nil)
		if err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if got != live {
			t.Error("want the live session returned")
		}
	})
	t.Run("a failed dial leaves the publisher holding no session", func(t *testing.T) {
		r := newConnectedRabbitMQ(t, &mockRMQConnection{}, &mockRMQChannel{}, func(string) (rmqConnection, rmqChannel, error) {
			return nil, nil, errors.New("dial error")
		})

		if _, err := r.connect(heldChannel(r)); err == nil {
			t.Fatal("got nil error, want an error")
		}
		if heldChannel(r) != nil {
			t.Error("want the dead session cleared after a failed dial")
		}
	})
	t.Run("a failed queue declare discards the new connection", func(t *testing.T) {
		chClosed, connClosed := false, false
		ch := &mockRMQChannel{
			queueDeclareMock: func(string) (amqp.Queue, error) {
				return amqp.Queue{}, errors.New("declare error")
			},
			closeMock: func() error { chClosed = true; return nil },
		}
		conn := &mockRMQConnection{closeMock: func() error { connClosed = true; return nil }}
		r := newTestRabbitMQ(t, []string{"account.create"}, func(string) (rmqConnection, rmqChannel, error) {
			return conn, ch, nil
		})

		if _, err := r.connect(nil); err == nil {
			t.Fatal("got nil error, want an error")
		}
		if !chClosed || !connClosed {
			t.Errorf("got channel closed %t and connection closed %t, want both closed", chClosed, connClosed)
		}
		if heldChannel(r) != nil {
			t.Error("want the undeclarable session not to be adopted")
		}
	})
	t.Run("reconnecting after Close never dials", func(t *testing.T) {
		r := newTestRabbitMQ(t, nil, nil) // a nil dial fails the test if used

		if err := r.Close(); err != nil {
			t.Fatalf("got %v error closing, want nil error", err)
		}
		if _, err := r.connect(nil); !errors.Is(err, ErrPublisherClosed) {
			t.Errorf("got %v, want it to wrap ErrPublisherClosed", err)
		}
	})
}

func TestDeclareQueues(t *testing.T) {
	t.Run("each queue is declared once", func(t *testing.T) {
		var declared []string
		ch := &mockRMQChannel{
			queueDeclareMock: func(name string) (amqp.Queue, error) {
				declared = append(declared, name)
				return amqp.Queue{Name: name}, nil
			},
		}

		if err := declareQueues(ch, []string{"account.create", "transfer.create"}); err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		want := []string{"account.create", "transfer.create"}
		if !slices.Equal(declared, want) {
			t.Errorf("got declared queues %v, want %v", declared, want)
		}
	})
	t.Run("a declare error is returned", func(t *testing.T) {
		ch := &mockRMQChannel{
			queueDeclareMock: func(string) (amqp.Queue, error) {
				return amqp.Queue{}, errors.New("declare error")
			},
		}

		if err := declareQueues(ch, []string{"account.create"}); err == nil {
			t.Error("got nil error, want an error")
		}
	})
}

func TestRabbitMQ_Close(t *testing.T) {
	t.Run("closes the channel and the connection", func(t *testing.T) {
		channelClosed, connClosed := 0, 0
		r := newConnectedRabbitMQ(t,
			&mockRMQConnection{closeMock: func() error { connClosed++; return nil }},
			&mockRMQChannel{closeMock: func() error { channelClosed++; return nil }},
			nil,
		)

		if err := r.Close(); err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if channelClosed != 1 {
			t.Errorf("got %d channel closes, want 1", channelClosed)
		}
		if connClosed != 1 {
			t.Errorf("got %d connection closes, want 1", connClosed)
		}

		// Close is idempotent: main's deferred close and any other caller
		// must not double-close the underlying session.
		if err := r.Close(); err != nil {
			t.Fatalf("got %v error on the second Close, want nil error", err)
		}
		if channelClosed != 1 || connClosed != 1 {
			t.Errorf("got %d channel and %d connection closes after a second Close, want 1 and 1", channelClosed, connClosed)
		}
	})
	t.Run("a publisher holding no session closes cleanly", func(t *testing.T) {
		r := newTestRabbitMQ(t, nil, nil) // a nil dial fails the test if used

		if err := r.Close(); err != nil {
			t.Errorf("got %v error, want nil error", err)
		}
	})
	t.Run("a channel close error still closes the connection", func(t *testing.T) {
		connClosed := false
		r := newConnectedRabbitMQ(t,
			&mockRMQConnection{closeMock: func() error { connClosed = true; return nil }},
			&mockRMQChannel{closeMock: func() error { return errors.New("close error") }},
			nil,
		)

		if err := r.Close(); err == nil {
			t.Error("got nil error, want the channel close error")
		}
		if !connClosed {
			t.Error("want the connection closed despite the channel close error")
		}
	})
	t.Run("waits for an in-flight connect and closes what it adopted", func(t *testing.T) {
		dialing := make(chan struct{})
		release := make(chan struct{})
		var chClosed, connClosed atomic.Bool
		ch := &mockRMQChannel{closeMock: func() error { chClosed.Store(true); return nil }}
		conn := &mockRMQConnection{closeMock: func() error { connClosed.Store(true); return nil }}
		r := newTestRabbitMQ(t, nil, func(string) (rmqConnection, rmqChannel, error) {
			close(dialing)
			<-release
			return conn, ch, nil
		})

		reconnected := make(chan error, 1)
		go func() {
			_, err := r.connect(nil)
			reconnected <- err
		}()
		<-dialing // the dial is in flight, so the connect already holds mu

		closed := make(chan error, 1)
		go func() { closed <- r.Close() }()

		close(release)
		if err := <-reconnected; err != nil {
			t.Errorf("got %v error reconnecting, want nil error", err)
		}
		if err := <-closed; err != nil {
			t.Errorf("got %v error closing, want nil error", err)
		}
		// Close cannot have run before the connect: the dial holds mu for
		// its whole duration. Had it somehow gone first, the connect would
		// have reported ErrPublisherClosed above and adopted nothing, so
		// seeing this session torn down is proof of the ordering.
		if !chClosed.Load() || !connClosed.Load() {
			t.Errorf("got channel closed %t and connection closed %t, want the adopted session torn down", chClosed.Load(), connClosed.Load())
		}
	})
	t.Run("waits for one dial, not one per queued publisher", func(t *testing.T) {
		// The broker is blackholed here: every dial fails, so connect's herd
		// guard never fires (it only spares a dial once one has succeeded)
		// and each queued publisher would otherwise dial in turn, with Close
		// waiting out all of them. Latching closed before Close takes mu is
		// what collapses that to a single dial at any N.
		//
		// The dial count is the assertion rather than a stopwatch: it's the
		// cause of the wait, and it holds exactly instead of within a
		// tolerance, so it can't flake on a loaded machine.
		for _, publishers := range []int{1, 16} {
			t.Run(strconv.Itoa(publishers), func(t *testing.T) {
				var dials atomic.Int64
				arrived := make(chan struct{}, publishers)
				releasePublishers := make(chan struct{})
				dialing := make(chan struct{}, 1)
				holdDial := make(chan struct{})

				dead := &mockRMQChannel{
					publishMock: func(context.Context, string, string, bool, bool, amqp.Publishing) error {
						arrived <- struct{}{}
						<-releasePublishers
						return amqp.ErrClosed
					},
				}
				r := newConnectedRabbitMQ(t, &mockRMQConnection{}, dead, func(string) (rmqConnection, rmqChannel, error) {
					dials.Add(1)
					select {
					case dialing <- struct{}{}:
					default:
					}
					<-holdDial
					return nil, nil, errors.New("dial error")
				})

				var wg sync.WaitGroup
				for range publishers {
					wg.Add(1)
					go func() {
						defer wg.Done()
						_ = r.Publish(context.Background(), "account.create", []byte(`{}`))
					}()
				}
				for range publishers {
					<-arrived // every publisher is inside the dead channel
				}
				close(releasePublishers) // they all fail and pile into connect

				<-dialing // one won mu and is dialing; the rest queue behind it
				closed := make(chan error, 1)
				go func() { closed <- r.Close() }()
				waitClosed(t, r) // latched, but Close is still queued on mu

				close(holdDial) // the dial fails, handing mu on to the queue
				if err := <-closed; err != nil {
					t.Errorf("got %v error closing, want nil error", err)
				}
				wg.Wait()

				if got := dials.Load(); got != 1 {
					t.Errorf("got %d dials for %d queued publishers, want exactly 1", got, publishers)
				}
			})
		}
	})
}

// waitClosed spins until Close has latched the shutdown flag, which it does
// before taking mu — so this returns while Close may still be queued on the
// lock, which is exactly the window the caller wants to observe.
func waitClosed(t *testing.T, r *RabbitMQ) {
	t.Helper()

	// Latching is one atomic store on an already-running goroutine, so any
	// wait beyond a scheduling hiccup means Close is blocked on mu first —
	// the regression this guards against, not a slow machine.
	deadline := time.Now().Add(2 * time.Second)
	for !r.closed.Load() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for Close to latch the shutdown flag; it must latch before taking mu, or it queues behind every publisher waiting to dial")
		}
		runtime.Gosched()
	}
}
