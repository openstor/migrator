<div align="center">

[![OpenStor Migrator — 从 MinIO 迁移到 OSXL 1.0](./.github/openstor-migrator-banner.svg)](https://github.com/openstor/migrator)

# OpenStor Migrator

[![许可证](https://img.shields.io/badge/License-AGPL%203.0-blue.svg)](./LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27.5-00ADD8.svg?logo=go&logoColor=white)](./go.mod)
[![Go 检查](https://github.com/openstor/migrator/actions/workflows/go.yml/badge.svg)](https://github.com/openstor/migrator/actions/workflows/go.yml)
[![发布](https://github.com/openstor/migrator/actions/workflows/release.yml/badge.svg)](https://github.com/openstor/migrator/actions/workflows/release.yml)

[English](./README.md) · 简体中文

[文档目录](./docs/README.md) · [安全策略](./SECURITY.md) · [参与贡献](./CONTRIBUTING.md)

</div>

OpenStor Migrator 是一个独立运行的迁移工具，用于把受支持的 MinIO 部署及其磁盘元数据转换为 OpenStor 原生的 **OSXL 1.0** 格式。它独立于 Apache-2.0 许可的 [OpenStor 服务端](https://github.com/openstor/openstor)。其生产/根模块（`github.com/openstor/migrator`）只共享公开的 Apache-2.0 `github.com/openstor/openstor/pkg/osxl`、`pkg/migration`、`pkg/s3/checksum` 与 `pkg/bucket/object/lock` 包。`test/e2e/driver` 下的嵌套测试驱动模块带有仅用于测试的 MinIO/来源依赖，`Dockerfile.test` 会为真实源端到端测试构建固定版本的 MinIO 源码；两者都不是 `migrator` 二进制的生产运行时依赖。

> [!IMPORTANT]
> 本仓库仅实现 Phase 6 初始受支持矩阵。转换前请阅读[规范](./docs/specs/2026-12-25-openstor-migrator-spec.md)并运行 `migrator check`。不支持的状态会 fail closed。在 [Phase 6 状态](./docs/zh_CN/status.md) 列出的发布门槛完成之前，请勿将其用于生产数据。

## 项目身份

- 仓库：`openstor/migrator`
- 项目名称：**OpenStor Migrator**（`migrator`）
- Go 模块：`github.com/openstor/migrator`
- 二进制：`migrator`
- 目标格式：通过公开包 `github.com/openstor/openstor/pkg/osxl` 与 `pkg/migration` 契约生成 OSXL 1.0，并由公开 `pkg/s3/checksum` 与 `pkg/bucket/object/lock` 编解码包校验目标元数据
- 许可证：GNU Affero General Public License v3.0（AGPL-3.0）

## 与 OpenStor 的关系

迁移工具与 Apache-2.0 的 OpenStor 产品系列刻意隔离：

- 生产/根 `github.com/openstor/migrator` 模块只可导入公开的 Apache-2.0 包 `github.com/openstor/openstor/pkg/osxl`、`github.com/openstor/openstor/pkg/migration`，以及公开的目标元数据编解码包 `pkg/s3/checksum` 与 `pkg/bucket/object/lock`。
- 不得导入 OpenStor 的 `internal/` 包、复制内部持久化 schema 或复制服务端内部实现。
- 嵌套的 `test/e2e/driver` 模块仅用于测试：它带有仅用于测试的 MinIO/来源依赖（包括 MinIO Admin/Go 客户端模块），并且只为端到端检查导入公开的 OpenStor 包。`Dockerfile.test` 只为真实源端到端测试构建固定版本的 MinIO 源码。两者都不是 `migrator` 二进制的生产运行时依赖。
- `openstor/openstor`、`openstor-cli`、`openstor-sdk` 与 `openstor-kits` 永不导入、调用、链接或打包迁移工具代码。

迁移会保护源数据并以整个集群为单位执行。转换必须在第一次写入之前验证完整的受支持源拓扑和元数据，对不支持的状态显式失败，并且绝不能留下可能被静默启动的部分转换部署。

## 为什么使用 AGPL-3.0？

本工具用于读取 MinIO 的存储元数据与系统状态并转换为 OpenStor 的 OSXL 1.0 格式。定义较新源格式和转换语义的 MinIO 版本使用 GNU AGPLv3，迁移工具的转换代码可能复用或改编这些 AGPLv3 代码及格式定义。将迁移工具以 AGPL-3.0 发布，可以使其与上游材料的 copyleft 义务保持一致，同时让 Apache-2.0 的 OpenStor 服务端、SDK、CLI 与 kits 不引入 AGPLv3 代码。

依赖边界是单向的：生产/根迁移工具模块只导入公开的 Apache-2.0 `pkg/osxl`、`pkg/migration`、`pkg/s3/checksum` 与 `pkg/bucket/object/lock` 包，OpenStor 的 Apache-2.0 仓库永不导入、调用或打包迁移工具代码。归属与许可证材料记录在 [`LICENSE`](./LICENSE) 和 [`NOTICE`](./NOTICE) 中。本说明是项目许可证决策，不构成法律意见；在作出公开发布声明前仍需审查来源与分发义务。

## 当前状态

初始受支持矩阵与真实源 Loop Device 端到端测试编排已实现：

- 严格 XL2 1.3 解析、通过 `pkg/osxl` 转换为 OSXL 1.0、metadata 键/表映射、经校验的现代 checksum/upload-identity/logical-parts/event-hold metadata 处理（含转换后的桶 Object Lock/版本控制上下文）、目标逻辑大小规则，以及物理分片/标记一致性（MinIO 内部 `crc` 被拒绝，且绝不被视为 S3 逻辑校验和）、bucket/IAM/config/notification 转换，以及通过 `pkg/migration` 生成目标系统对象。
- 事务 CLI：`check`、`convert`、`verify`、`recover`、`rollback`，包含源数据保留备份、持久日志、分阶段提交、指纹重校验，以及在进入提交意图（commit intent）后拒绝回滚。
- `Dockerfile.test`、Loop Device 编排、测试驱动与 `.github/workflows/e2e.yml`，固定 MinIO `7aac2a2c5b7c882e68c1ce017d8256be2feea27f` 与 OpenStor `af5fee1bfe6a4005809823a7ca8cc225a610ba8f`（通过 `--console-address` 与 `E2E_ADMIN_ENDPOINT` 启用并连接管理监听器）。

四节点 Loop Device 真实源端到端测试已在本地执行并通过（check、convert、verify、OpenStor 回读、IAM/服务账号、Webhook 通知、quota、object lock、变更与重启）。上一目标 `8653d37ae007` 上的 GitHub Actions Loop Device E2E 已**通过**（[运行 53078340527](https://github.com/openstor/migrator/actions/runs/53078340527)，`Dockerfile.test` 已在该运行中构建执行）；当前目标 `af5fee1bfe6a` 的 Loop Device E2E 也已**通过**（[运行 53091057914](https://github.com/openstor/migrator/actions/runs/53091057914)），发布镜像的 publish 与 promote 工作流已**通过**（[publish](https://github.com/openstor/migrator/actions/runs/53081712722)、[promote](https://github.com/openstor/migrator/actions/runs/53081983110)，发布版本 `RELEASE.2027-01-01T03-15-48Z`）；法务/来源发布签核仍需完成。详见 [Phase 6 状态](./docs/zh_CN/status.md) 与[来源账本](./docs/provenance.md)。

- **目标契约固定版本：**根模块固定 `github.com/openstor/openstor v0.0.0-20270101045006-af5fee1bfe6a`（提交 `af5fee1bfe6a`），用于上述四个公开包。该目标固定版本已通过公共 Go 模块代理 `https://proxy.golang.org` 在全新空模块缓存下用 `go get` 生成并校验 `go.sum`。

## 用法

运维指南、受支持矩阵摘要、安全不变量、恢复流程与 Kubernetes 示例发布在 https://openstor.dev/topics/zh-cn-migrator/。

### 容器镜像

本仓库仅将多架构（`linux/amd64`、`linux/arm64`）镜像发布到 `ghcr.io/openstor/migrator`。

- `:canary` 与 `:sha-<short>` 跟踪 `main` 构建。
- 不可变的 `RELEASE.YYYY-MM-DDTHH-MM-SSZ` 标签由发布标签构建。
- `:latest` 仅在发布并验证后通过摘要单独提升。

迁移工作请使用经过审核的发布标签，而不是 `:canary`：

```sh
docker run --rm ghcr.io/openstor/migrator:<reviewed-tag> --version
```

挂载四个离线的源硬盘根目录以及状态与备份目录，并通过环境变量提供密钥值。在作出任何生产使用声明前，仍须满足 [Phase 6 状态](./docs/zh_CN/status.md) 中的发布门槛。

### 构建

构建 `migrator` 并准备四个离线的源硬盘根目录：

```sh
go build -o migrator .
./migrator check --source-root /mnt/src/disk1 --source-root /mnt/src/disk2 \
  --source-root /mnt/src/disk3 --source-root /mnt/src/disk4 \
  --master-key-file /secure/master.key --target-root-credentials-file /secure/target.creds
./migrator convert --source-root /mnt/src/disk1 --source-root /mnt/src/disk2 \
  --source-root /mnt/src/disk3 --source-root /mnt/src/disk4 \
  --state-dir /secure/migrator-state --backup-dir /secure/migrator-backup \
  --master-key-file /secure/master.key --target-root-credentials-file /secure/target.creds
./migrator verify --state-dir /secure/migrator-state
./migrator recover --state-dir /secure/migrator-state [--commit]
./migrator rollback --state-dir /secure/migrator-state
```

密钥文件必须是常规的非符号链接文件，且不得对同组或其他用户开放权限（模式 `0600`）。也可使用以下环境变量替代：`OPENSTOR_MIGRATOR_MASTER_KEY`、`OPENSTOR_MIGRATOR_SOURCE_CREDENTIALS` 与 `OPENSTOR_MIGRATOR_TARGET_ROOT_CREDENTIALS`。进入 `COMMIT_INTENT` 后将拒绝 `rollback`；`recover --commit` 会将已完全暂存的事务向前提交。

## 仓库结构

- `main.go`、`cmd/` — CLI 入口与密钥文件处理。
- `internal/source/xl2/` — 严格的固定版本 XL2 1.3 解析器与 bitrot 校验。
- `internal/convert/` — fail-closed 的 metadata/对象/系统文档转换。
- `internal/transaction/` — 备份、日志、暂存、提交、恢复与回滚。
- `test/e2e/` — 测试驱动、固定源清单与 Loop Device 端到端测试编排。
- `Dockerfile.test`、`.github/workflows/e2e.yml` — 从源码构建的真实源端到端测试。
- `Dockerfile`、`Dockerfile.ci`、`.github/workflows/{docker,release,publish-release,promote-release,release-checks}.yml` — 源码/CI 容器镜像、不可变发布暂存、发布与摘要提升。
- `scripts/` — 仓库边界检查与发布/镜像验证辅助脚本。
- `docs/` — 规范、状态与来源账本。
- `LICENSE`、`NOTICE` — AGPL-3.0 许可证与来源声明。

## 开发

使用 Go 1.27.5 或更新版本：

```sh
go build ./...
go test ./...
go vet ./...
make check
```

`make check` 包含 Go 测试/vet/边界检查以及离线发布/镜像工具测试（`scripts/test_release_*.py`）。

执行 `go build -o migrator .` 后运行 `migrator --version`。

如发现疑似安全问题，请通过 [SECURITY.md](./SECURITY.md) 私下报告。提交变更前请阅读 [CONTRIBUTING.md](./CONTRIBUTING.md)。

## 许可证与来源

OpenStor Migrator 使用 [GNU Affero General Public License v3.0](./LICENSE) 许可证。许可证理由、上游 MinIO AGPLv3 来源以及其所消费的公开 `pkg/osxl`、`pkg/migration`、`pkg/s3/checksum` 与 `pkg/bucket/object/lock` 包的 Apache-2.0 声明见 [`NOTICE`](./NOTICE) 和 [`docs/provenance.md`](./docs/provenance.md)。

OpenStor Migrator 是独立项目，与 MinIO 或任何上游项目均无隶属、认可或赞助关系。
