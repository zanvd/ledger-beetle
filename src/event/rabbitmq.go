package event

import (
	"context"
	"fmt"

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
}

func NewRabbitMQ(ctx context.Context, url string) (*RabbitMQ, error) {
	var conn *amqp.Connection
	var ch *amqp.Channel

	if err := retryWithJitter(ctx, defaultConnectMaxAttempts, defaultConnectInitialDelay, defaultConnectMaxDelay, func() error {
		c, err := amqp.Dial(url)
		if err != nil {
			return fmt.Errorf("error connecting to rabbitmq: %w", err)
		}

		channel, err := c.Channel()
		if err != nil {
			_ = c.Close()
			return fmt.Errorf("error opening rabbitmq channel: %w", err)
		}

		conn, ch = c, channel
		return nil
	}); err != nil {
		return nil, err
	}

	return &RabbitMQ{conn: conn, channel: ch}, nil
}

// Publish routes payload to a queue named dest via the default exchange,
// declaring the queue if it doesn't already exist.
func (r *RabbitMQ) Publish(ctx context.Context, dest string, payload []byte) error {
	if _, err := r.channel.QueueDeclare(dest, true, false, false, false, nil); err != nil {
		return fmt.Errorf("error declaring rabbitmq queue %q: %w", dest, err)
	}

	if err := r.channel.PublishWithContext(ctx, "", dest, false, false, amqp.Publishing{
		ContentType: "application/json",
		Body:        payload,
	}); err != nil {
		return fmt.Errorf("error publishing rabbitmq message to queue %q: %w", dest, err)
	}

	return nil
}

func (r *RabbitMQ) Close() error {
	if err := r.channel.Close(); err != nil {
		_ = r.conn.Close()
		return fmt.Errorf("error closing rabbitmq channel: %w", err)
	}
	return r.conn.Close()
}
