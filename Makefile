# ledger 构建 / 测试 / 安装入口。
#
#   make build                   # 编译后端到 bin/ledger
#   make install                 # 编译并安装到 /usr/local/bin/ledger
#   make install PREFIX=$HOME/.local   # 无需 sudo 的安装位置
#   make help                    # 查看全部目标

SHELL := /bin/bash

APP       ?= ledger
PKG       ?= ./cmd/api
BIN_DIR   ?= bin
BINARY    := $(BIN_DIR)/$(APP)

# 安装位置：$(DESTDIR)$(BINDIR)/$(APP)，BINDIR 默认 $(PREFIX)/bin。
PREFIX    ?= /usr/local
BINDIR    ?= $(PREFIX)/bin
DESTDIR   ?=

GO        ?= go
GOFLAGS   ?=
LDFLAGS   ?= -s -w

.DEFAULT_GOAL := help
.PHONY: help deps build install uninstall web-build test vet fmt run clean

help: ## 显示可用目标
	@awk 'BEGIN {FS = ":.*##"; printf "\n用法: make <目标>\n\n"} /^[a-zA-Z_-]+:.*?##/ {printf "  \033[36m%-12s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)
	@echo

deps: ## 下载 Go 依赖（前端依赖见 deps-web）
	$(GO) mod download

deps-web: ## 安装前端依赖（npm ci）
	npm --prefix frontend ci

build: ## 编译后端二进制到 bin/ledger
	@mkdir -p $(BIN_DIR)
	$(GO) build -trimpath $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(BINARY) $(PKG)

install: build ## 编译并安装后端二进制到 $(DESTDIR)$(BINDIR)
	install -d $(DESTDIR)$(BINDIR)
	install -m 0755 $(BINARY) $(DESTDIR)$(BINDIR)/$(APP)

uninstall: ## 删除已安装的后端二进制
	rm -f $(DESTDIR)$(BINDIR)/$(APP)

web-build: deps-web ## 构建前端到 frontend/dist
	npm --prefix frontend run build

test: ## 运行全部 Go 测试
	$(GO) test ./...

vet: ## 静态检查
	$(GO) vet ./...

fmt: ## 格式化 Go 代码
	$(GO) fmt ./...

run: ## 本地启动 API（需先导出环境变量）
	$(GO) run $(PKG)

clean: ## 清理构建产物
	rm -rf $(BIN_DIR) frontend/dist
