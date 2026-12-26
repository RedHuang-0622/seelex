# Seelex Makefile
# 跨平台构建与打包

DEFAULT_VERSION := $(shell sed -n 's/^var Version = "\([^"]*\)"/\1/p' internal/buildinfo/version.go)
VERSION ?= $(if $(DEFAULT_VERSION),$(DEFAULT_VERSION),dev)
ARCHIVE_VERSION := $(patsubst v%,%,$(VERSION))
DIST ?= dist
POWERSHELL ?= powershell.exe
LOCAL_CONFIG ?= config/accounts.yaml
SMOKE_TARGET ?=
CONFIRMED ?=
# TUI 产物（seelex.exe）组合根（-tags tui）；2026-11-21 用户裁决 mono 退役，
# 发布链指向 infra/tui（原 infra/mono 全形态产物已删除）。
SEELEX_TUI_BUILD_PACKAGE ?= ./infra/tui
GUI_PACKAGE := seelex-v$(ARCHIVE_VERSION)-windows-amd64-gui
ARCHIVE_DIR := $(DIST)/archive
GUI_ARCHIVE := $(ARCHIVE_DIR)/$(GUI_PACKAGE).zip
GUI_CHECKSUM := $(GUI_ARCHIVE).sha256
# P6 Linux GUI 交付树（cgo + GTK/WebKit，只能由 Linux 侧构建）
LINUX_GUI_DIR := $(DIST)/linux-amd64-gui
LINUX_GUI_PACKAGE := seelex-v$(ARCHIVE_VERSION)-linux-amd64-gui
LINUX_GUI_ARCHIVE := $(ARCHIVE_DIR)/$(LINUX_GUI_PACKAGE).tar.gz
LINUX_GUI_CHECKSUM := $(LINUX_GUI_ARCHIVE).sha256
LINUX_GUI_DOCKER_IMAGE ?= ubuntu:22.04
# 品牌图：仓库内唯一事实源（入库），打包时复制进每个交付树，交付文件夹自足。
BRAND_LOGO := gui/icons/seelex-logo.png

# 目标平台: OS/ARCH
PLATFORMS := windows/amd64 linux/amd64 darwin/amd64 darwin/arm64

.PHONY: all release rebuild clean build build-im package clean-gui build-gui dev-build-gui sync-dev-plugins publish-build-gui rebuild-gui publish-rebuild-gui stage-gui smoke-gui deploy-gui rollback-gui release-dev dev-flow guard-dist guard-dist-layout guard-version guard-local-config build-linux-gui pack-linux-gui clean-linux-gui help

## all: 安全清理、构建所有平台并打包
all: release

## release: 按 clean -> build -> package 顺序生成跨平台发布包
release: rebuild
	@$(MAKE) package VERSION="$(VERSION)" DIST="$(DIST)"
	@echo "=== 完成 ==="

## rebuild: 清理全部 dist 后重新构建所有平台
rebuild: clean
	@$(MAKE) build VERSION="$(VERSION)" DIST="$(DIST)"

## build: 仅构建二进制
build:
	@echo "[build] 版本: $(VERSION)"
	@for p in $(PLATFORMS); do \
		os=$$(echo $$p | cut -d/ -f1); \
		arch=$$(echo $$p | cut -d/ -f2); \
		ext=""; \
		[ "$$os" = "windows" ] && ext=".exe"; \
		outdir="$(DIST)/$$os-$$arch"; \
		out="$$outdir/seelex$$ext"; \
		mkdir -p "$$outdir"; \
		echo "  GOOS=$$os GOARCH=$$arch -> $$out"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch \
			go build -trimpath -buildvcs=false -tags tui -ldflags="-s -w -buildid= -X github.com/RedHuang-0622/seelex/internal/buildinfo.Version=$(VERSION)" -o "$$out" $(SEELEX_TUI_BUILD_PACKAGE) || exit 1; \
	done
	@echo "[build] 完成"

## build-im: 构建 im 驱动产物 seelex-im.exe（-tags im，v26 Dot-IM 第四驱动）。
## 只产当前平台一个二进制，不进 package 发布树（渠道凭据与 dot 绑定随数据根走）。
build-im:
	@echo "[build-im] 版本: $(VERSION)"
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -tags im 		-ldflags="-s -w -buildid= -X github.com/RedHuang-0622/seelex/internal/buildinfo.Version=$(VERSION)" 		-o "$(DIST)/seelex-im.exe" $(SEELEX_TUI_BUILD_PACKAGE)

## package: 复制运行时文件进平台树, 归档到 dist/archive/, 生成 sha256
package:
	@mkdir -p "$(ARCHIVE_DIR)"
	@for p in $(PLATFORMS); do \
		os=$$(echo $$p | cut -d/ -f1); \
		arch=$$(echo $$p | cut -d/ -f2); \
		outdir="$(DIST)/$$os-$$arch"; \
		echo "[copy] $$outdir"; \
		mkdir -p "$$outdir/config"; \
		cp config/accounts.example.yaml "$$outdir/config/"; \
		cp config/README.md "$$outdir/config/"; \
		cp config/mcp.example.yaml config/search_engine.example.yaml "$$outdir/config/"; \
		cp config/seele.yaml config/seelex.yaml "$$outdir/config/"; \
		if [ -d plugins ]; then cp -r plugins "$$outdir/"; find "$$outdir/plugins" -name '*.local.yaml' -delete; else echo "[plugins] 仓库没有 plugins/（缺件：外包内容随发布包分发）：本平台树零插件"; fi; \
		bash scripts/build-mbd-bridge.sh $$os $$arch "$$outdir" || exit 1; \
		cp -r agents "$$outdir/"; \
		cp LICENSE CHANGELOG.md README.md "$$outdir/"; \
		[ ! -f README_EN.md ] || cp README_EN.md "$$outdir/"; \
		cp "$(BRAND_LOGO)" "$$outdir/seelex-logo.png"; \
		dirname="seelex-v$(ARCHIVE_VERSION)-$$os-$$arch"; \
		cp -r "$$outdir" "$(ARCHIVE_DIR)/$$dirname"; \
		tar -czf "$(ARCHIVE_DIR)/$$dirname.tar.gz" -C "$(ARCHIVE_DIR)" "$$dirname"; \
		if command -v sha256sum >/dev/null 2>&1; then \
			(cd "$(ARCHIVE_DIR)" && sha256sum "$$dirname.tar.gz" > "$$dirname.tar.gz.sha256"); \
		fi; \
		rm -rf "$(ARCHIVE_DIR)/$$dirname"; \
	done
	@echo "[package] 完成: $(ARCHIVE_DIR)"

## guard-dist: 拒绝对仓库 dist 之外的路径执行 clean
guard-dist:
	@test "$(abspath $(DIST))" = "$(abspath dist)" || { \
		echo "refusing to clean unexpected DIST=$(DIST)"; \
		exit 1; \
	}

## guard-dist-layout: dist 根只允许规范分区 (P1 平台树 / P2 seelex-gui-dev / P3 archive / P4 dev / P5 stage-gui)
guard-dist-layout: guard-dist
	@for entry in $$(ls -A "$(DIST)" 2>/dev/null || true); do \
		case "$$entry" in \
			windows-*|linux-*|darwin-*|seelex-gui-dev|archive|dev|stage-gui|bin|.seelex) ;; \
			*) echo "unexpected entry under dist/ (layout drift): $$entry"; exit 1 ;; \
		esac; \
	done
	@echo "[guard-dist-layout] ok: dist root is canonical"

## guard-version: 拒绝可能形成路径逃逸的版本字符串
guard-version:
	@case "$(VERSION)" in \
		""|*[!A-Za-z0-9._-]*) echo "refusing unsafe VERSION=$(VERSION)"; exit 1 ;; \
		*) ;; \
	esac

## guard-local-config: 本地 GUI 构建必须提供真实账号配置
guard-local-config:
	@test -f "$(LOCAL_CONFIG)" || { \
		echo "local GUI account configuration is missing; set LOCAL_CONFIG to an existing file"; \
		exit 1; \
	}

## clean: 清理派生产物分区 (P1 平台树 / P3 archive / P4 dev / P5 stage-gui), 默认保留 P2 dev GUI 基线
clean: guard-dist guard-dist-layout
	@echo "[clean] $(abspath $(DIST)) partitions (P2 seelex-gui-dev kept unless CLEAN_DEV=1)"
	@for p in $(PLATFORMS); do \
		os=$$(echo $$p | cut -d/ -f1); \
		arch=$$(echo $$p | cut -d/ -f2); \
		rm -rf -- "$(DIST)/$$os-$$arch"; \
	done
	rm -rf -- "$(DIST)/archive" "$(DIST)/dev" "$(DIST)/stage-gui" "$(LINUX_GUI_DIR)"
	@if [ -d "$(DIST)/seelex-gui-dev" ]; then \
		if [ "$(CLEAN_DEV)" = "1" ]; then \
			echo "[clean] removing $(DIST)/seelex-gui-dev (explicit CLEAN_DEV=1)"; \
			rm -rf -- "$(DIST)/seelex-gui-dev"; \
		else \
			echo "[clean] keep $(DIST)/seelex-gui-dev (user data; set CLEAN_DEV=1 to remove)"; \
		fi; \
	fi

## clean-gui: 只清理当前版本 Windows GUI 发布归档 (dist/archive)
clean-gui: guard-dist guard-version
	@echo "[clean-gui] $(GUI_ARCHIVE) $(GUI_CHECKSUM)"
	rm -rf -- "$(GUI_ARCHIVE)" "$(GUI_CHECKSUM)" "$(ARCHIVE_DIR)/.stage-$(GUI_PACKAGE)"

## clean-linux-gui: 只清理 Linux GUI 交付树 (P6) 与当前版本归档
clean-linux-gui: guard-dist guard-version
	@echo "[clean-linux-gui] $(LINUX_GUI_DIR) $(LINUX_GUI_ARCHIVE)"
	rm -rf -- "$(LINUX_GUI_ARCHIVE)" "$(LINUX_GUI_CHECKSUM)" "$(LINUX_GUI_DIR)" "$(ARCHIVE_DIR)/$(LINUX_GUI_PACKAGE)"

## build-linux-gui: 构建 Linux GUI（cgo + GTK/WebKit）并落进 P6 交付树 dist/linux-amd64-gui/
##   默认走 Docker (ubuntu:22.04, webkit2gtk-4.0)；在 Linux 主机上也可用 --native 直接构建
##   国内网络加速（可选）：
##     make build-linux-gui VERSION=v0.1.1 LINUX_GUI_APT_MIRROR=https://mirrors.aliyun.com
##     （若 _tmp/go1.26.1-linux-amd64.tar.gz 存在会自动复用，省掉容器内 60MB 下载）
build-linux-gui: guard-version
	@bash scripts/build-linux-gui.sh --version "$(VERSION)" $(LINUX_GUI_BUILD_ARGS)

## pack-linux-gui: 用已有二进制补齐 Linux GUI 交付树（不重建）
##   STAGED_LINUX_GUI=/path/to/seelex-gui（VM/容器内构建的产物）
pack-linux-gui: guard-version
	@bash scripts/build-linux-gui.sh --version "$(VERSION)" --pack-only $(if $(STAGED_LINUX_GUI),--binary "$(STAGED_LINUX_GUI)")

## build-gui: dev-build-gui 的兼容别名
build-gui: dev-build-gui

## dev-build-gui: 构建开发用 Windows GUI，并不透明复制本地账号配置
dev-build-gui: guard-version guard-local-config
	$(POWERSHELL) -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass \
		-File scripts/build-gui.ps1 -Version "$(VERSION)" -BuildKind Dev -LocalConfigPath "$(LOCAL_CONFIG)"

## publish-build-gui: 构建可发布 Windows GUI，只包含公开配置 example
publish-build-gui: guard-version
	$(POWERSHELL) -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass \
		-File scripts/build-gui.ps1 -Version "$(VERSION)" -BuildKind Publish

## rebuild-gui: 按 clean-gui -> build-gui 顺序重建 Windows GUI
rebuild-gui: clean-gui
	@$(MAKE) dev-build-gui VERSION="$(VERSION)" DIST="$(DIST)" POWERSHELL="$(POWERSHELL)" LOCAL_CONFIG="$(LOCAL_CONFIG)"

## publish-rebuild-gui: 清理并重建只含 example 的可发布 Windows GUI
publish-rebuild-gui: clean-gui
	@$(MAKE) publish-build-gui VERSION="$(VERSION)" DIST="$(DIST)" POWERSHELL="$(POWERSHELL)"

## sync-dev-plugins: 把仓库 plugins/ 的随包载荷全局覆写进 P2 dev GUI 基线（多余条目移到 _plugins-removed/）
##   Deploy 会自动跑它；单独跑用于"只想让运行树跟上仓库、不换二进制"的场景。
sync-dev-plugins:
	@$(POWERSHELL) -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass \
		-File scripts/sync-dev-plugins.ps1

## stage-gui: 阶段1 构建新 GUI 二进制到暂存区 dist/stage-gui（P5，不触碰基线工作区）
stage-gui: guard-version
	$(POWERSHELL) -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass \
		-File scripts/seelex-flow.ps1 -Stage Stage -Version "$(VERSION)"

## smoke-gui: 对暂存区/指定二进制做无头冒烟测试（SMOKE_TARGET 可指定路径）
smoke-gui: guard-version
	$(POWERSHELL) -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass \
		-File scripts/seelex-flow.ps1 -Stage Smoke -Version "$(VERSION)" -SmokeTarget "$(SMOKE_TARGET)"

## deploy-gui: 阶段2 部署暂存区二进制到基线工作区（进程检测+确认+stash 备份）
deploy-gui: guard-version
	$(POWERSHELL) -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass \
		-File scripts/seelex-flow.ps1 -Stage Deploy -Version "$(VERSION)" $(if $(CONFIRMED),-Yes)

## rollback-gui: 从 stash 回滚基线工作区到上一个可用版本
rollback-gui: guard-version
	$(POWERSHELL) -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass \
		-File scripts/seelex-flow.ps1 -Stage Rollback -Version "$(VERSION)" $(if $(CONFIRMED),-Yes)

## release-dev: 阶段3 构建各平台发布包（需 VERSION=tag，仅 example 配置，不清空 dist）
release-dev: guard-version
	$(POWERSHELL) -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass \
		-File scripts/seelex-flow.ps1 -Stage Release -Version "$(VERSION)" $(if $(CONFIRMED),-Yes)

## dev-flow: 一键分阶段流程 Stage -> Smoke -> Deploy -> Smoke -> Release（交互确认）
dev-flow: guard-version
	$(POWERSHELL) -NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass \
		-File scripts/seelex-flow.ps1 -Stage All -Version "$(VERSION)" $(if $(CONFIRMED),-Yes)

## help: 显示帮助
help:
	@echo "可用目标:"
	@sed -n 's/^## //p' Makefile
