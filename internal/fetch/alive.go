package fetch

import "context"

type aliveKey struct{}

// WithAlive returns a context that calls f each time a page or file arrives
// for the work it belongs to. The job list uses it to tell a download that is
// getting somewhere from one stuck on a dead connection.
func WithAlive(ctx context.Context, f func()) context.Context {
	return context.WithValue(ctx, aliveKey{}, f)
}

// Alive says a page or file arrived for the work ctx belongs to. Every
// fetcher calls it on success.
func Alive(ctx context.Context) {
	if f, ok := ctx.Value(aliveKey{}).(func()); ok {
		f()
	}
}
