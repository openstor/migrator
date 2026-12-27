<div align="center">

[![OpenStor Migrator — 从 MinIO 迁移到 OSXL 1.0](./.github/openstor-migrator-banner.svg)](https://github.com/openstor/migrator)

# OpenStor Migrator

[![许可证](https://img.shields.io/badge/License-AGPL%203.0-blue.svg)](./LICENSE)
[![Go](https://img.shields.io/badge/Go-1.27.5-00ADD8.svg?logo=go&logoColor=white)](./go.mod)
[![Go 检查](https://github.com/openstor/migrator/actions/workflows/go.yml/badge.svg)](https://github.com/openstor/migrator/actions/workflows/go.yml)

[English](./README.md) · 简体中文

[文档目录](./docs/README.md) · [安全策略](./SECURITY.md) · [参与贡献](./CONTRIBUTING.md)

</div>

OpenStor Migrator 是一个独立运行的迁移工具，用于把受支持的 MinIO 部署及其磁盘元数据转换为 OpenStor 原生的 **OSXL 1.0** 格式。它独立于 Apache-2.0 许可的 [OpenStor 服务端](https://github.com/openstor/openstor)，只共享公开的 Apache-2.0 `github.com/openstor/openstor/pkg/osxl`、`github.com/openstor/openstor/pkg/migration`、`pkg/s3/checksum` 与 `pkg/bucket/object/lock` 包。

> [!IMPORTANT]
> 当前仓库处于 Phase 6 的初始项目搭建阶段，迁移命令尚未实现。请勿将其用于生产数据。

## 项目身份

- 仓库：`openstor/migrator`
- 项目名称：**OpenStor Migrator**（`migrator`）
- Go 模块：`github.com/openstor/migrator`
- 二进制：`migrator`
- 目标格式：通过公开包 `github.com/openstor/openstor/pkg/osxl` 与 `pkg/migration` 契约生成 OSXL 1.0，并由公开 `pkg/s3/checksum` 与 `pkg/bucket/object/lock` 编解码包校验目标元数据
- 许可证：GNU Affero General Public License v3.0（AGPL-3.0）

## 与 OpenStor 的关系

迁移工具与 Apache-2.0 的 OpenStor 产品系列刻意隔离：

- `openstor/migrator` 可以导入公开的 Apache-2.0 包 `github.com/openstor/openstor/pkg/osxl`、`github.com/openstor/openstor/pkg/migration`，以及公开的目标元数据编解码包 `pkg/s3/checksum` 与 `pkg/bucket/object/lock`。
- 不得导入 OpenStor 的 `internal/` 包、复制内部持久化 schema 或复制服务端内部实现。
- `openstor/openstor`、`openstor-cli`、`openstor-sdk` 与 `openstor-kits` 永不导入、调用、链接或打包迁移工具代码。

迁移会保护源数据并以整个集群为单位执行。转换必须在第一次写入之前验证完整的受支持源拓扑和元数据，对不支持的状态显式失败，并且绝不能留下可能被静默启动的部分转换部署。

## 为什么使用 AGPL-3.0？

本工具用于读取 MinIO 的存储元数据与系统状态并转换为 OpenStor 的 OSXL 1.0 格式。定义较新源格式和转换语义的 MinIO 版本使用 GNU AGPLv3，迁移工具的转换代码可能复用或改编这些 AGPLv3 代码及格式定义。将迁移工具以 AGPL-3.0 发布，可以使其与上游材料的 copyleft 义务保持一致，同时让 Apache-2.0 的 OpenStor 服务端、SDK、CLI 与 kits 不引入 AGPLv3 代码。

依赖边界是单向的：迁移工具只导入公开的 Apache-2.0 `pkg/osxl`、`pkg/migration`、`pkg/s3/checksum` 与 `pkg/bucket/object/lock` 包，OpenStor 的 Apache-2.0 仓库永不导入、调用或打包迁移工具代码。归属与许可证材料记录在 [`LICENSE`](./LICENSE) 和 [`NOTICE`](./NOTICE) 中。本说明是项目许可证决策，不构成法律意见；在作出公开发布声明前仍需审查来源与分发义务。

## 当前状态

初始受支持矩阵与真实源 Loop Device 端到端测试编排已实现：严格 XL2 1.3 解析、通过 `pkg/osxl` 转换为 OSXL 1.0、metadata 键映射（含转换后桶 Object Lock/版本控制上下文、目标逻辑大小规则与物理分片/标记一致性校验）、bucket/IAM/config/notification 转换、通过 `pkg/migration` 生成目标系统对象，以及 `check`、`convert`、`verify`、`recover`、`rollback` 事务 CLI。

四节点 Loop Device 真实源端到端测试已在本地执行并通过（check、convert、verify、OpenStor 回读、IAM/服务账号、Webhook 通知、quota、object lock、变更与重启）。GitHub Actions E2E 工作流与容器镜像构建尚未执行；法务/来源发布签核仍需完成。详见 [Phase 6 状态](./docs/zh_CN/status.md) 与[来源账本](./docs/provenance.md)。

## 开发

使用 Go 1.27.5 或更新版本：

```sh
go build ./...
go test ./...
go vet ./...
```

执行 `go build -o migrator .` 后运行 `migrator --version`。

如发现疑似安全问题，请通过 [SECURITY.md](./SECURITY.md) 私下报告。提交变更前请阅读 [CONTRIBUTING.md](./CONTRIBUTING.md)。

## 许可证与来源

OpenStor Migrator 使用 [GNU Affero General Public License v3.0](./LICENSE) 许可证。许可证理由、上游 MinIO AGPLv3 来源以及其所消费的公开 `pkg/osxl`、`pkg/migration`、`pkg/s3/checksum` 与 `pkg/bucket/object/lock` 包的 Apache-2.0 声明见 [`NOTICE`](./NOTICE)。

OpenStor Migrator 是独立项目，与 MinIO 或任何上游项目均无隶属、认可或赞助关系。
