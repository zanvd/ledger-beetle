package queue

import "context"

type NoOpQueue struct{}

func (q NoOpQueue) Publish(context.Context, string, []byte) error { return nil }
