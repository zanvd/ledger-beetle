package event

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	amqp "github.com/rabbitmq/amqp091-go"
)

var rabbitmqTestLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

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
		r := &RabbitMQ{channel: ch, logger: rabbitmqTestLogger}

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
		r := &RabbitMQ{channel: ch, logger: rabbitmqTestLogger}

		if err := r.Publish(ctx, "account.create", []byte(`{}`)); err == nil {
			t.Error("got nil error, want an error")
		}
		if calls != defaultPublishMaxAttempts {
			t.Errorf("got %d publish attempts, want %d", calls, defaultPublishMaxAttempts)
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
		r := &RabbitMQ{channel: ch, logger: rabbitmqTestLogger}

		if err := r.Publish(ctx, "account.create", []byte(`{}`)); err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if calls != defaultPublishMaxAttempts {
			t.Errorf("got %d publish attempts, want %d", calls, defaultPublishMaxAttempts)
		}
	})
}

// TestDeclareQueues exercises the queue declaration that happens once,
// at RabbitMQ connection setup (see NewRabbitMQ).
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
		if len(declared) != len(want) || declared[0] != want[0] || declared[1] != want[1] {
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
	channelClosed, connClosed := false, false
	r := &RabbitMQ{
		channel: &mockRMQChannel{
			closeMock: func() error {
				channelClosed = true
				return nil
			},
		},
		conn: &mockRMQConnection{
			closeMock: func() error {
				connClosed = true
				return nil
			},
		},
		logger: rabbitmqTestLogger,
	}

	if err := r.Close(); err != nil {
		t.Fatalf("got %v error, want nil error", err)
	}
	if !channelClosed {
		t.Error("want channel to be closed")
	}
	if !connClosed {
		t.Error("want connection to be closed")
	}
}
