package gate

import "context"

type fallbackKey struct{}

func WithFallback(ctx context.Context, why string) context.Context {
	return context.WithValue(ctx, fallbackKey{}, why)
}

func FallbackOf(ctx context.Context) string {
	why, _ := ctx.Value(fallbackKey{}).(string)
	return why
}
