package main

import (
	"context"
	"log/slog"
	"os"
	"testing"

	"go.uber.org/dig"
)

// TestProvidersResolve 使用 dig 的 DryRun 校验依赖图完整且无重复绑定。
func TestProvidersResolve(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	container := dig.New(dig.DryRun(true))
	if err := registerProviders(container, logger, ctx, cancel); err != nil {
		t.Fatalf("register providers: %v", err)
	}
	if err := container.Invoke(func(*application) error { return nil }); err != nil {
		t.Fatalf("resolve application: %v", err)
	}
}
