# Phase 6 状态

[English](../status.md) · 简体中文

当前阶段：固定源/目标矩阵的 Phase 6 初始实现已完成；真实源 Loop Device 端到端测试已在本地通过。

## 已完成

- 项目身份：`migrator`（仓库 `openstor/migrator`，模块 `github.com/openstor/migrator`，二进制 `migrator`）。
- AGPL-3.0 许可证、`NOTICE` 与[来源账本](../provenance.md)。
- 固定到 `github.com/openstor/openstor v0.0.0-20270101045006-af5fee1bfe6a`（提交 `af5fee1bfe6a`）的公开 Apache-2.0 OpenStor 包：`pkg/osxl`、`pkg/migration`、`pkg/s3/checksum` 与 `pkg/bucket/object/lock`；`migration.TargetFormatVersion` 保持为 `1`。已通过公共 Go 模块代理 `https://proxy.golang.org` 在全新空模块缓存下用 `go get` 生成并校验 `go.sum`。
- 包边界：生产/根 `github.com/openstor/migrator` 模块只导入上述四个公开包。嵌套的 `test/e2e/driver` 模块仅用于测试，带有仅用于测试的 MinIO/来源依赖，`Dockerfile.test` 只为端到端测试构建固定版本 MinIO 源码；两者都不是 `migrator` 二进制的生产运行时依赖。
- 严格 XL2 1.3 解析器、bitrot 校验、OSXL 1.0 转换、metadata/键映射、bucket/IAM/config/notification 转换与目标系统对象生成。
- 针对已完成对象的现代状态映射：校验和元数据、分片校验和状态、已完成上传身份、逻辑分片标记与 Object Lock event-hold 状态。只有在完整状态通过公开目标编解码器校验，并与对象版本、桶名/对象名、转换后的桶 Object Lock/版本控制状态、目标逻辑大小规则（压缩 actual-size、加密解密后大小、旧版明文回退）以及转换后的物理分片/标记布局一致时才逐字节保留；畸形、不完整、冲突、未知或出现在删除标记上的状态一律 fail closed。MinIO 内部 `crc` 会被拒绝，绝不转换为 S3 逻辑校验和；活动分片与源端 OpenStor 前缀键继续保持 fail closed。
- 事务 CLI `check`、`convert`、`verify`、`recover`、`rollback`，包含源数据备份、持久日志、staging、指纹重校验、前向恢复以及 COMMIT_INTENT 后拒绝回滚。
- 固定 MinIO `7aac2a2c5b7c882e68c1ce017d8256be2feea27f` 与当前 OpenStor E2E 提交 `af5fee1bfe6adb17b37779b2c34ffd51d1a6096b`（同步固定于 `test/e2e/sources.json` 与 `run-e2e.sh` `target_commit`）的 `Dockerfile.test`、Loop Device 编排、测试驱动与 `.github/workflows/e2e.yml`。
- 沿用 OpenStor 项目方案的容器镜像与时间戳发布工作流：`Dockerfile`、`Dockerfile.ci`、Canary `.github/workflows/docker.yml`、`.github/workflows/release.yml` 中的不可变发布镜像暂存、手动 `.github/workflows/publish-release.yml`、基于摘要的 `.github/workflows/promote-release.yml`，以及覆盖发布/镜像辅助脚本的离线 `.github/workflows/release-checks.yml`。
- metadata 映射/注入、现代校验和/上传身份/逻辑分片/event-hold 校验与往返转换、notification/lifecycle/quota/config 转换、服务账号 token 重签、XL2 严格解码/签名、事务提交/回滚/前向恢复/指纹漂移的单元测试。

## 已执行证据

- 本地 Linux 四节点 Loop Device 真实源端到端测试：**历史上曾在初始目标 `5de4f9c738e9aeebd5cf670776e6bcaf2d8a855c` 上通过**（check、convert、verify、OpenStor 四节点回读、IAM/服务账号、Webhook 通知、quota、object lock、变更与重启）。该次运行早于现代对象状态映射与刷新后的 `8653d37ae007` 目标模块固定版本，不能作为这些行的证据。
- `GOWORK=off go test ./... -count=1`、聚焦 `GOWORK=off go test -race ./internal/convert -count=1`、`go build ./...`、`go vet ./...`、`bash scripts/check-boundary.sh` 与 `git diff --check`：**通过**（运行记录见 SDD Task 18 日志）。

## 未验证 / 待完成门槛

- 尚未针对现代目标固定版本重新运行真实源 MinIO 端到端测试，也未覆盖真实源对象携带 `x-minio-internal-crc` 或精确版本化现代状态/event-hold 键的场景。这些映射与拒绝仅由合成转换夹具及目标公开编解码器测试覆盖；真实源场景仍未验证。
- 目标 `go.mod` 固定版本刷新（`v0.0.0-20270101045006-af5fee1bfe6a`）与全新模块缓存下公共 Go 模块代理可用性：**已验证**。
- 目标 pin 位置（`go.mod`、`Dockerfile.test` `OPENSTOR_REF`、`test/e2e/sources.json` `target.commit`、`run-e2e.sh` `target_commit`、`.github/workflows/e2e.yml` 默认 `OPENSTOR_REF`）均已刷新到 `af5fee1bfe6adb17b37779b2c34ffd51d1a6096b`。
- 刷新目标提交上的 GitHub Actions `.github/workflows/e2e.yml` Loop Device E2E：**已在 CI 验证通过**（运行 [https://github.com/openstor/migrator/actions/runs/53078340527](https://github.com/openstor/migrator/actions/runs/53078340527)，migrator 提交 `c937ce563c39dd0cd8f2fb162b7bcd17a1999835`，目标提交 `8653d37ae007db17b37779b2c34ffd51d1a6096b`），该运行同时在 GitHub Actions 中构建并执行了 `Dockerfile.test` 镜像。管理监听器接线（`--console-address` 与 `E2E_ADMIN_ENDPOINT`/`adminHost`）已随该运行执行。本环境非 root 未在本地执行 Loop Device，以上 GitHub Actions 运行为实际执行证据。
- 当前目标 OpenStor `af5fee1bfe6a4005809823a7ca8cc225a610ba8f`（`v0.0.0-20270101045006-af5fee1bfe6a`，启动期子系统 nil 防护修复）：模块 pin 已通过公共代理 `https://proxy.golang.org` 在全新空 `GOMODCACHE` 下用 `go get` 刷新并以 `-mod=readonly` 验证（**本地已验证**）。本地 shell 非 root **未执行** Loop Device 测试（**本地未验证**）；该目标上的 GitHub Actions `.github/workflows/e2e.yml` Loop Device E2E **已通过**（**CI 已验证**），见运行 [run 53091057914](https://github.com/openstor/migrator/actions/runs/53091057914)（migrator 提交 `3ac17664126e07135c52b133458c8411aa845fc7`，目标提交 `af5fee1bfe6a4005809823a7ca8cc225a610ba8f`），同次 `go.yml`（`53091057876`）、`release-checks.yml`（`53091057928`）及服务端 `af5fee1` 上的 `Four-node S3 E2E`（`53090690663`）也全部通过。上方历史运行 `53078340527` 测试的是旧目标 `8653d37ae007`。
- 镜像构建、canary、草稿 release、publish 与 promote 工作流已**在 GitHub Actions 通过**，对应发布版本 `RELEASE.2027-01-01T03-15-48Z`（[publish](https://github.com/openstor/migrator/actions/runs/53081712722)、[promote](https://github.com/openstor/migrator/actions/runs/53081983110)；GHCR `ghcr.io/openstor/migrator:RELEASE.2027-01-01T03-15-48Z` digest 与 `release-manifest.json` 及 `:latest` 一致）。`Dockerfile.ci` 构建与发布工作流在远端 GitHub Actions 执行而非本机；发布/镜像辅助脚本与配置约束已通过 `python3 -m unittest discover -s scripts -p 'test_release_*.py' -v` 离线验证。
- SBOM 生成以及完整发布制品/许可证/容器隔离检查尚未自动化。
- 公开发布或兼容性声明前仍需完成法务/来源签核。

## 必须满足的门槛

转换实现必须满足 `AGENTS.md` 与[规范](../specs/2026-12-25-openstor-migrator-spec.md) 中的 fail-closed、源数据保护、全集群事务、语义等价和安全要求，并在每个受支持源版本上通过真实源 Loop Device 端到端验收。未执行的测试只能标记为“未验证”。
