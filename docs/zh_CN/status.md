# Phase 6 状态

[English](../status.md) · 简体中文

当前阶段：Phase 6 规范已完成，迁移实现尚未开始。

## 已完成

- 项目名称与身份：`migrator`（仓库 `openstor/migrator`，模块 `github.com/openstor/migrator`，二进制 `migrator`）。
- AGPL-3.0 许可证与来源说明，以及与 Apache-2.0 OpenStor 产品系列的单向边界。
- 最小可构建 CLI 骨架（仅版本与帮助）、基础测试与 CI。
- README、工程指南、安全策略、贡献指南与 issue/PR 模板。
- [Phase 6 规范](../specs/2026-12-25-openstor-migrator-spec.md)，包含：
  - 初始固定 MinIO `main` 四节点、每节点单 Loop Device 的受支持源矩阵；
  - 严格的 XL2 1.3 → OSXL 1.0 语义 metadata 转换与拒绝规则；
  - target-owned `pkg/migration` 系统文档/系统对象契约；
  - 源数据备份、持久日志、前向恢复与回滚边界；
  - 使用 Loop Device 的强制 `Dockerfile.test` 真实源端到端测试与 OpenStor 回读；
  - GitHub Actions `ubuntu-latest` 资源预算与清理设计；
  - AGPL/Apache-2.0 来源与发布隔离门槛。

## 尚未开始

- `github.com/openstor/openstor/pkg/migration` target-owned 契约实现。
- XL2 1.3 源解析器、OSXL 转换器、metadata/key 映射与系统 metadata 转换。
- 事务化 CLI（`check`、`convert`、`verify`、`recover`、`rollback`）。
- `Dockerfile.test`、Loop Device 集群测试编排、测试驱动与真实源端到端 workflow。
- 故障注入、负向测试矩阵、SBOM/来源校验以及法务/来源签核。

## 必须满足的门槛

转换实现必须满足 `AGENTS.md` 与[规范](../specs/2026-12-25-openstor-migrator-spec.md) 中的 fail-closed、源数据保护、全集群事务、语义等价和安全要求，并在每个受支持源版本上通过真实源 Loop Device 端到端验收。未执行的测试只能标记为“未验证”。
