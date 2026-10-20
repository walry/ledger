// Command api 是财报分析助手应用的装配入口。
//
// 依赖关系通过 uber-go/dig 描述：providers.go 声明"如何构造"，本文件只负责
// 创建容器、注入进程级依赖并启动应用生命周期。
package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"

	"go.uber.org/dig"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	container := dig.New()
	if err := registerProviders(container, logger, ctx, stop); err != nil {
		logger.Error("build dependency container", "error", err)
		os.Exit(1)
	}

	if err := container.Invoke(func(app *application) error {
		return app.Run()
	}); err != nil {
		logger.Error("application exited with error", "error", err)
		os.Exit(1)
	}
}
