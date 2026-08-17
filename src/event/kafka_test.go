package event

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/twmb/franz-go/pkg/kgo"
)

var kafkaTestLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

type mockKafkaClient struct {
	produceSyncMock func(ctx context.Context, rs ...*kgo.Record) kgo.ProduceResults
	closeMock       func()
}

func (c *mockKafkaClient) ProduceSync(ctx context.Context, rs ...*kgo.Record) kgo.ProduceResults {
	return c.produceSyncMock(ctx, rs...)
}

func (c *mockKafkaClient) Close() {
	if c.closeMock != nil {
		c.closeMock()
	}
}

func TestKafka_Publish(t *testing.T) {
	ctx := context.Background()

	t.Run("record is produced to the given topic", func(t *testing.T) {
		var gotRecords []*kgo.Record
		c := &mockKafkaClient{
			produceSyncMock: func(_ context.Context, rs ...*kgo.Record) kgo.ProduceResults {
				gotRecords = rs
				res := make(kgo.ProduceResults, 0, len(rs))
				for _, r := range rs {
					res = append(res, kgo.ProduceResult{Record: r})
				}
				return res
			},
		}
		k := &Kafka{client: c, logger: kafkaTestLogger}

		if err := k.Publish(ctx, "account.create", []byte(`{"id":1}`)); err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if len(gotRecords) != 1 {
			t.Fatalf("got %d records produced, want 1", len(gotRecords))
		}
		if gotRecords[0].Topic != "account.create" {
			t.Errorf("got topic %q, want %q", gotRecords[0].Topic, "account.create")
		}
		if string(gotRecords[0].Value) != `{"id":1}` {
			t.Errorf("got value %q, want %q", gotRecords[0].Value, `{"id":1}`)
		}
	})
	t.Run("a produce error is retried and eventually returned", func(t *testing.T) {
		calls := 0
		c := &mockKafkaClient{
			produceSyncMock: func(_ context.Context, rs ...*kgo.Record) kgo.ProduceResults {
				calls++
				return kgo.ProduceResults{{Record: rs[0], Err: errors.New("kafka error")}}
			},
		}
		k := &Kafka{client: c, logger: kafkaTestLogger}

		if err := k.Publish(ctx, "account.create", []byte(`{}`)); err == nil {
			t.Error("got nil error, want an error")
		}
		if calls != defaultPublishMaxAttempts {
			t.Errorf("got %d produce attempts, want %d", calls, defaultPublishMaxAttempts)
		}
	})
	t.Run("a transient produce error is retried and recovers", func(t *testing.T) {
		calls := 0
		c := &mockKafkaClient{
			produceSyncMock: func(_ context.Context, rs ...*kgo.Record) kgo.ProduceResults {
				calls++
				if calls < defaultPublishMaxAttempts {
					return kgo.ProduceResults{{Record: rs[0], Err: errors.New("kafka error")}}
				}
				return kgo.ProduceResults{{Record: rs[0]}}
			},
		}
		k := &Kafka{client: c, logger: kafkaTestLogger}

		if err := k.Publish(ctx, "account.create", []byte(`{}`)); err != nil {
			t.Fatalf("got %v error, want nil error", err)
		}
		if calls != defaultPublishMaxAttempts {
			t.Errorf("got %d produce attempts, want %d", calls, defaultPublishMaxAttempts)
		}
	})
}

func TestKafka_Close(t *testing.T) {
	closed := false
	c := &mockKafkaClient{
		closeMock: func() {
			closed = true
		},
	}
	k := &Kafka{client: c, logger: kafkaTestLogger}

	k.Close()

	if !closed {
		t.Error("want client to be closed")
	}
}
