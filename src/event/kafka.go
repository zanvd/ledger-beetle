package event

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/twmb/franz-go/pkg/kgo"
)

type kafkaClient interface {
	ProduceSync(ctx context.Context, rs ...*kgo.Record) kgo.ProduceResults
	Close()
}

type Kafka struct {
	client kafkaClient
	logger *slog.Logger
}

func NewKafka(ctx context.Context, logger *slog.Logger, brokers []string) (*Kafka, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	if err != nil {
		return nil, fmt.Errorf("error creating Kafka client: %w", err)
	}

	attempt := 0
	if err := retryWithJitter(ctx, defaultConnectMaxAttempts, defaultConnectInitialDelay, defaultConnectMaxDelay, func() error {
		attempt++
		if err := client.Ping(ctx); err != nil {
			logger.WarnContext(ctx, "failed to connect to Kafka, retrying", "attempt", attempt, "error", err)
			return err
		}
		return nil
	}); err != nil {
		client.Close()
		return nil, fmt.Errorf("error connecting to Kafka: %w", err)
	}

	logger.DebugContext(ctx, "connected to Kafka")
	return &Kafka{client: client, logger: logger}, nil
}

func (k *Kafka) Publish(ctx context.Context, dest string, payload []byte) error {
	attempt := 0
	if err := retryWithJitter(ctx, defaultPublishMaxAttempts, defaultPublishInitialDelay, defaultPublishMaxDelay, func() error {
		attempt++
		res := k.client.ProduceSync(ctx, &kgo.Record{Topic: dest, Value: payload})
		if err := res.FirstErr(); err != nil {
			k.logger.WarnContext(ctx, "failed to produce Kafka message, retrying", "topic", dest, "attempt", attempt, "error", err)
			return err
		}
		return nil
	}); err != nil {
		k.logger.ErrorContext(ctx, "failed to produce Kafka message", "topic", dest, "error", err)
		return fmt.Errorf("error producing Kafka message to topic %q: %w", dest, err)
	}
	k.logger.DebugContext(ctx, "produced Kafka message", "topic", dest)
	return nil
}

func (k *Kafka) Close() {
	k.logger.Debug("closing Kafka client")
	k.client.Close()
}
