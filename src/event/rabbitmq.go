package event

import (
	"context"
	"fmt"
	"log/slog"

	amqp "github.com/rabbitmq/amqp091-go"
)

type rmqChannel interface {
	PublishWithContext(ctx context.Context, exchange, key string, mandatory, immediate bool, msg amqp.Publishing) error
	QueueDeclare(name string, durable, autoDelete, exclusive, noWait bool, args amqp.Table) (amqp.Queue, error)
	Close() error
}

type rmqConnection interface {
	Close() error
}

type RabbitMQ struct {
	conn    rmqConnection
	channel rmqChannel
	logger  *slog.Logger
}

func NewRabbitMQ(ctx context.Context, logger *slog.Logger, url string, queues []string) (*RabbitMQ, error) {
	var conn *amqp.Connection
	var ch *amqp.Channel

	attempt := 0
	if err := retryWithJitter(ctx, defaultConnectMaxAttempts, defaultConnectInitialDelay, defaultConnectMaxDelay, func() error {
		attempt++

		c, err := amqp.Dial(url)
		if err != nil {
			logger.WarnContext(ctx, "failed to connect to RabbitMQ, retrying", "attempt", attempt, "error", err)
			return fmt.Errorf("error connecting to RabbitMQ: %w", err)
		}

		channel, err := c.Channel()
		if err != nil {
			_ = c.Close()
			logger.WarnContext(ctx, "failed to open RabbitMQ channel, retrying", "attempt", attempt, "error", err)
			return fmt.Errorf("error opening RabbitMQ channel: %w", err)
		}

		if err := declareQueues(channel, queues); err != nil {
			_ = channel.Close()
			_ = c.Close()
			logger.WarnContext(ctx, "failed to declare RabbitMQ queues, retrying", "attempt", attempt, "error", err)
			return err
		}

		conn, ch = c, channel
		return nil
	}); err != nil {
		return nil, err
	}

	logger.DebugContext(ctx, "connected to RabbitMQ", "url", url, "queues", queues)
	return &RabbitMQ{conn: conn, channel: ch, logger: logger}, nil
}

// declareQueues declares each destination queue once. Called only from
// NewRabbitMQ, at connection setup.
func declareQueues(ch rmqChannel, queues []string) error {
	for _, q := range queues {
		if _, err := ch.QueueDeclare(q, true, false, false, false, nil); err != nil {
			return fmt.Errorf("error declaring RabbitMQ queue %q: %w", q, err)
		}
	}
	return nil
}

// Publish routes payload to a queue named dest via the default exchange.
// dest must already have been declared at setup (see NewRabbitMQ).
func (r *RabbitMQ) Publish(ctx context.Context, dest string, payload []byte) error {
	attempt := 0
	if err := retryWithJitter(ctx, defaultPublishMaxAttempts, defaultPublishInitialDelay, defaultPublishMaxDelay, func() error {
		attempt++

		if err := r.channel.PublishWithContext(ctx, "", dest, false, false, amqp.Publishing{
			ContentType: "application/json",
			Body:        payload,
		}); err != nil {
			r.logger.WarnContext(ctx, "failed to publish RabbitMQ message, retrying", "queue", dest, "attempt", attempt, "error", err)
			return fmt.Errorf("error publishing RabbitMQ message to queue %q: %w", dest, err)
		}

		return nil
	}); err != nil {
		r.logger.ErrorContext(ctx, "failed to publish RabbitMQ message", "queue", dest, "error", err)
		return err
	}

	r.logger.DebugContext(ctx, "published RabbitMQ message", "queue", dest)
	return nil
}

func (r *RabbitMQ) Close() error {
	r.logger.Debug("closing RabbitMQ connection")
	if err := r.channel.Close(); err != nil {
		_ = r.conn.Close()
		return fmt.Errorf("error closing RabbitMQ channel: %w", err)
	}
	return r.conn.Close()
}
