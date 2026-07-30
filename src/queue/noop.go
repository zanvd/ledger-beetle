package queue

import "context"

type NoOp struct{}

func (q NoOp) Publish(context.Context, string, []byte) error { return nil }
