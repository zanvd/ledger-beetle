package event

import (
	"context"
	"fmt"

	"github.com/twmb/franz-go/pkg/kgo"
)

type kafkaClient interface {
	ProduceSync(ctx context.Context, rs ...*kgo.Record) kgo.ProduceResults
	Close()
}

type Kafka struct {
	client kafkaClient
}

func NewKafka(ctx context.Context, brokers []string) (*Kafka, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...))
	if err != nil {
		return nil, fmt.Errorf("error creating kafka client: %w", err)
	}

	if err := retryWithJitter(ctx, defaultConnectMaxAttempts, defaultConnectInitialDelay, defaultConnectMaxDelay, func() error {
		return client.Ping(ctx)
	}); err != nil {
		client.Close()
		return nil, fmt.Errorf("error connecting to kafka: %w", err)
	}

	return &Kafka{client: client}, nil
}

func (k *Kafka) Publish(ctx context.Context, dest string, payload []byte) error {
	res := k.client.ProduceSync(ctx, &kgo.Record{Topic: dest, Value: payload})
	if err := res.FirstErr(); err != nil {
		return fmt.Errorf("error producing kafka message to topic %q: %w", dest, err)
	}
	return nil
}

func (k *Kafka) Close() {
	k.client.Close()
}
