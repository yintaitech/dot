# Phoenix Business integration plan

**Internal coordination — not part of Bead's public product definition or public roadmap.**

This record preserves the previously approved joint requirements review and project sequencing. It belongs to private project coordination; before opening the repository, migrate it to a private project tracker and review the entire publication history. Removing a file alone does not remove it from Git history.

Version: V0.1 — Review candidate
Decision: 负责人已同意分阶段研发路线，并要求系统需求规格与 Phoenix Business 联合评审（2026-12-13）。
Scope: 仅设计和研发规划；不授权正式编码、真实数据、付费实验、生产上线或 Phoenix Business 架构切换。

## 1. Sequence and gates

| 阶段 | 交付物 | 退出条件 |
|---|---|---|
| Definition | DEFINITION.md | 系统使命、定位、通用边界、CLI 与权威边界经评审确认 |
| Requirements | SRS、参考场景、需求追溯矩阵、联合评审纪要 | G-SRS：Bead 与 Phoenix Business 联合评审通过，负责人确认 |
| HLD | 逻辑模型、事务与版本架构、部署/信任模型、设计决策 | 关键决策及可实现性评审确认 |
| DD | CLI、远端协议、存储模型、事务/并发/恢复、测试规格 | 详细设计一致性及独立评审通过；编码另行授权 |
| PoC | 确定性核心原型 | 原子事务、独立版本域、历史等核心正负例通过 |
| Verification | 工程验证报告 | 故障注入、并发、权限、备份恢复、规模、三场景通用性及对照通过 |
| Release | 首个稳定基线、契约版本、发布及恢复手册 | G-BEAD：独立验收、已知限制及集成准入确认 |
| Integration | Phoenix Business 简化 HLD/DD、差异矩阵、集成验收计划 | G-INTEGRATION：架构修订评审完成，正式实施另行授权 |

任何阶段不得以文档通过代替工程验证。阶段可因发现问题回退，禁止自动晋级。

## 2. 与 Phoenix Business 的研发顺序

按此前讨论，Phoenix Business 先完成 DD-01B～DD-08 的 Git 参考设计，固定其可评审基线；其正式 M0/编码/生产实施暂不进入，除非负责人另行明确裁决。Bead Definition 可先完成，正式联合需求裁决以完整、固定的 Phoenix Business DD 为依据。若其尚未完成，不声称联合评审通过，不提前修改其设计。

Bead 验证成功后，以实际已证明的能力重新设计并简化 Phoenix Business，不建设不必要的生产级 Git Adapter。若 Bead 未通过，保留 Git 参考设计供重新选型。不得静默降低可信要求。

## 3. Requirements：联合评审为强制门禁

### 3.1 输入

- Bead 已确认 Definition。
- Phoenix Business 固定提交 SHA/标签的完整 DD、相应 HLD、决策与验收要求。
- 当前需求来源入口：[DD-03](https://github.com/yintaitech/phoenix-business/blob/main/docs/dd/DD-03-trusted-transactions-and-storage.md)、[DD-03 协议附录](https://github.com/yintaitech/phoenix-business/blob/main/docs/dd/DD-03-protocol-and-recovery.md)、[HLD-04](https://github.com/yintaitech/phoenix-business/blob/main/docs/hld/HLD-04-data-and-git-storage.md)。此处 main 链接仅供导航，不是已冻结的评审基线。
- 两个非经营领域的独立合成参考场景及负例。

### 3.2 交付物（拟议文件组织）

| 文件 | 内容 |
|---|---|
| docs/requirements/SRS.md | 稳定编号需求、语义、优先级、非目标、可验证验收标准 |
| docs/requirements/reference-scenarios.md | 三场景、状态与事务序列、异常及边界 |
| Private integration tracker: phoenix-business-traceability.md | 源 DD 条款 → Bead 需求 → 验收 → 业务层保留/迁移责任 |
| Private integration tracker: G-SRS joint review record | 双方基线 SHA、评审角色、发现、修订证据、未决事项和裁决 |

### 3.3 双方评审视角

- Phoenix Business 需求方：完整性、语义保真、安全门槛、是否真正简化 Harness；明确什么不能下沉给 Bead。
- Bead 基础设施方：领域中立、通用原语、边界、可实现性、规模及一致性；拒绝直接植入经营专属对象。
- 独立评审：逐项检查需求追溯、失败语义、跨域/控制条件、权限和验收可证性。
- 负责人裁决：明确双方结论及未决问题处理；不预设任何尚未指定的评审人身份。

### 3.4 G-SRS 通过标准

1. 固定两个仓库实际评审提交 SHA，引用 DD-01B～DD-08 及相关 HLD，确认无遗漏。
2. 每项关键需求具备稳定 ID、来源、通用定义、边界、验收证据；不适用/延期项注明理由及影响。
3. 统一原子接受覆盖资产、Acceptance、Proof、必要控制、版本和回执；明确外部副作用、外部授权边界、未知结果与撤权/STOP 顺序。
4. 独立版本域、精确历史、共享唯一性、固定快照、增量、授权隔离、幂等、备份恢复有明确要求。
5. 非经营场景证明抽象不依赖 Phoenix Business 本体。
6. 明确 Git 特有机制可消除、Bead 可承担、Harness 必须保留的三类责任；未经验证能力不得作为已实现的简化。
7. 双方正式评审结论记录，阻断项关闭，负责人确认进入 HLD。未通过时继续需求修订。

## 4. Three reference scenarios

| 场景 | 核心需求 | 最小负例 |
|---|---|---|
| 企业持续经营（Phoenix Business） | 多资产/控制原子接受、客户独立版本、历史证据、共享来源约束 | 撤权/STOP 与提交竞争、重复来源、崩溃及回执丢失 |
| AI Agent 长期记忆 | 多记忆域、认知更正、旧证据精确引用、未决责任不被覆盖（通用资产关系由应用解释） | 旧版本引用错误、并发修订、归档后历史不可丢失 |
| 知识库版本管理 | 内容寻址与复用、固定快照、增量读取、版本差异 | 缓存陈旧、断线上传、越权 hash 查询、删除后历史仍可读（按授权） |

不需要真实模型、真实客户或外部渠道即可进行核心验证；具体测试预算与环境另行确认。

## 5. Engineering and integration criteria

以当前 Git 方案需求与安全断言为对照（不是要求实现 Git Adapter）。工程验证须覆盖历史等价、原子性、幂等、网络断开、崩溃、并发隔离、授权、备份恢复、性能和长期历史增长。阈值在设计/验收前确定。不得仅以代码行数证明简化。

Phoenix Business 回归评审须以 Bead 稳定契约及验证报告为依据，对照原 HLD/DD 给出保留、迁移、删除、重新验证四类差异。特别明确 DD-03 的 Git/SQLite 协调、DD-04 生命周期、DD-05 快照、DD-06 外部执行、DD-07 隔离、DD-08 验收的责任归属。

当前无 BVS/Bead 实现或验证结果；本路线不证明任何存储能力已满足生产要求。


## 6. Reference integration mapping

Tenant → Namespace; Customer → Version Domain; 经营对象 → Asset; Acceptance → 应用事务元数据；FactRef/历史证据 → 精确历史引用；Run/STOP/来源占用 → 通用条件及控制状态。

Agent 自主读取授权快照及历史、准备候选；Harness 负责业务合法性、授权、审核及构造正式事务，使用 CLI 提交；Bead 负责通用访问控制、条件校验及原子持久化。Agent 不获得权威写入凭据，不得因 CLI 可用而扩大历史读取范围。Bead 不直接依赖 Phoenix Business 代码或本体。集成验收应度量真实架构简化而不放宽业务语义或安全保证。
