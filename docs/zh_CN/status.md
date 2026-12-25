# Phase 6 状态

[English](../status.md) · 简体中文

当前阶段：固定源/目标矩阵的 Phase 6 初始实现已完成；真实源 Loop Device 端到端测试已在本地通过。

## 已完成

- 项目身份：`migrator`（仓库 `openstor/migrator`，模块 `github.com/openstor/migrator`，二进制 `migrator`）。
- AGPL-3.0 许可证、`NOTICE` 与[来源账本](../provenance.md)。
- target-owned `github.com/openstor/openstor/pkg/migration` 契约（固定 OpenStor commit `248b2f91ce9fedd505538736cbe317036293d165`）。
- 严格 XL2 1.3 解析器、bitrot 校验、OSXL 1.0 转换、metadata/键映射、bucket/IAM/config/notification 转换与目标系统对象生成。
- 事务 CLI `check`、`convert`、`verify`、`recover`、`rollback`，包含源数据备份、持久日志、staging、指纹重校验、前向恢复以及 COMMIT_INTENT 后拒绝回滚。
- 固定 MinIO `7aac2a2c5b7c882e68c1ce017d8256be2feea27f` 与 OpenStor `248b2f91ce9fedd505538736cbe317036293d165` 的 `Dockerfile.test`、Loop Device 编排、测试驱动与 `.github/workflows/e2e.yml`。
- metadata 映射/注入、notification/lifecycle/quota/config 转换、服务账号 token 重签、XL2 严格解码/签名、事务提交/回滚/前向恢复/指纹漂移的单元测试。

## 已执行证据

- 本地 Linux 四节点 Loop Device 真实源端到端测试：**通过**（check、convert、verify、OpenStor 四节点回读、IAM/服务账号、Webhook 通知、quota、object lock、变更与重启）。
- `GOWORK=off go test ./...`、`go build ./...`、`go vet ./...`、`git diff --check`：**通过**。

## 未验证 / 待完成门槛

- `.github/workflows/e2e.yml` 与 `Dockerfile.test` 镜像构建尚未在 GitHub Actions 或 Docker 中执行。
- SBOM 生成以及完整发布制品/许可证/容器隔离检查尚未自动化。
- 公开发布或兼容性声明前仍需完成法务/来源签核。

## 必须满足的门槛

转换实现必须满足 `AGENTS.md` 与[规范](../specs/2026-12-25-openstor-migrator-spec.md) 中的 fail-closed、源数据保护、全集群事务、语义等价和安全要求，并在每个受支持源版本上通过真实源 Loop Device 端到端验收。未执行的测试只能标记为“未验证”。
