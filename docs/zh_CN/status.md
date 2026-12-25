# Phase 6 状态

[English](../status.md) · 简体中文

当前阶段：仓库骨架与项目身份已建立，迁移实现尚未开始。

## 已完成

- 项目名称与身份：`migrator`（仓库 `openstor/migrator`，模块 `github.com/openstor/migrator`，二进制 `migrator`）。
- AGPL-3.0 许可证与来源说明，以及与 Apache-2.0 OpenStor 产品系列的单向边界。
- 最小可构建 CLI 骨架（仅版本与帮助）、基础测试与 CI。
- README、工程指南、安全策略、贡献指南与 issue/PR 模板。

## 尚未开始

- 独立的 Phase 6 架构规范与受支持源/后端/拓扑矩阵。
- 源格式只读解析、语义 metadata 映射、策略/ARN/target 转换。
- 本地 SSE/压缩/inline/版本/transition 等价性验证。
- 全集群 pre-flight、事务日志、备份、提交与回滚。
- 真实源端到端验收、故障注入、权限与授权等价性测试。

## 必须满足的门槛

转换实现必须满足 `AGENTS.md` 中的 fail-closed、源数据保护、全集群事务、语义等价和安全要求，并在每个受支持源版本上通过真实源克隆验收。未执行的测试只能标记为“未验证”。
