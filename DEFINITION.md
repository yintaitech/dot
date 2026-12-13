# Bead · System Definition

Version: V0.2 — Review candidate
Status: 系统定义候选；研发路线已获负责人同意，具体需求、技术方案及生产准入待分阶段评审。

## 1. Mission

**Every change, connected.**

让每一次变化，成为连续历史的一部分。

Bead 将状态变化可靠、完整、可追溯地串联起来，使应用能够理解过去、恢复历史、识别变化，并在明确的事务边界内持续演进。

## 2. Definition

Bead 是面向持久化状态的通用事务型版本控制系统（Transactional Version Control System, TVCS）。它为具有稳定身份的资产提供独立版本控制、原子事务、不可变历史、精确引用、快照、变化查询及完整性验证能力。版本化资产及关联控制状态能够在统一事务中一致地演进。

Bead 独立于业务领域、开发语言和数据表达形式。企业经营、Agent 长期记忆、知识库等均为应用场景，而非系统边界。Git 是版本控制思想的参考，不是兼容目标。

Bead 对外仅提供 `bead` CLI，面向人、脚本和应用；不提供对外 HTTP/RPC API、MCP Server 或应用集成 SDK。CLI 并不排斥远程服务端或内部通信协议。

## 3. Design principles

- **History as a First-Class Citizen**：正式接受的变化具有稳定身份、事务归属和可追溯历史；不能普通改写或丢弃历史。治理性删除/迁移须另有明确可信流程。
- **State as Versioned Assets**：资产身份与内容、路径、物理存储及版本独立；未变化资产无需生成新版本。
- **Transaction as the Atomic Boundary**：约定的资产版本、控制状态、约束、事务元数据、证明和回执一起生效或都不生效。
- **Independent Version Domains**：版本域独立演进；无关域的变化不造成版本冲突；共享依赖、跨域约束仍须可靠核验。
- **Storage and Representation Separation**：JSON、Markdown、文件及其他字节内容可作为资产表达；本地视图不是第二权威。
- **Infrastructure without Domain Semantics**：应用决定变化的业务合法性；Bead 强制执行通用存储契约、访问权限与事务条件，不理解 Customer、Run、STOP、审批等业务概念。
- **CLI Only**：稳定、非交互、可机器读取的命令契约；支持标准输入、文件/流、JSON 输出、明确退出码及协议版本；诊断与正式结果分离。
- **Single Authority**：一个权威存储范围只有一个正式接受历史；本地可离线准备候选，不支持离线多主正式接受。
- **Incremental by Design**：增量传输和存储，完整逻辑历史、一致快照、原子接受。

## 4. Core model

| 概念 | 通用定义 |
|---|---|
| Namespace | 逻辑数据隔离、管理及共享约束边界 |
| Version Domain | 独立演进的版本控制域 |
| Asset | 具有稳定身份的版本化数据单元 |
| Content | 资产版本对应的不可变内容 |
| Revision | 版本域中已接受的状态 |
| Transaction | 一组原子生效的状态变化 |
| Change | 事务产生的实际变化 |
| Snapshot | 指定版本对应的完整逻辑状态 |
| Reference | 精确引用资产、版本或事务 |
| Control State | 参与条件检查及原子更新的控制状态 |
| Transaction Receipt | 持久可查询的正式事务结果 |
| Proof | 事务和历史完整性的可验证材料 |

具体 ID、父链、审计序列、版本推进及控制历史策略留待需求和设计裁决。不能用物理数据库位置或内容摘要替代资产身份。共享约束不应迫使所有域采用同一个经营版本基线。

## 5. Required capability directions

以下是系统定义层的能力方向；规范化需求、优先级、验收口径由 SRS 确定。

### 5.1 Versions and history

独立版本域；稳定资产身份；新增、修改、逻辑删除；历史版本精确解析；完整快照、历史查询、Diff。历史状态不得被当前状态替代；未变化内容可复用。控制状态的审计与历史策略须明确。

### 5.2 Unified atomic transaction

一次 CLI 调用提交完整事务描述，权威端在同一个足够隔离的数据库事务中检查预期版本、完整相关依赖及控制条件，执行多资产变更、共享唯一性/占用、控制更新、证明、版本推进和回执登记。不能要求调用者用多次命令拼接原子性。外部系统副作用不属于这一保证；外部条件须由应用转化为可信可同步条件或明确阻断。

### 5.3 Concurrency and conflicts

不同域独立演进；首期优先论证域级乐观并发、共享条件与唯一性约束。冲突时拒绝或按契约返回明确结果，不自动合并业务语义，不擅自覆盖。更细粒度检测须另证完整读取依赖；数据库死锁/序列化失败与业务冲突、结果未知应明确区分。

### 5.4 Integrity, idempotency and recovery

内容寻址、内容复用、完整性验证、历史缺失及损坏检测；证明的信任模型须明确，普通不可变历史不等于防特权管理员篡改。稳定请求身份与实际输入绑定，同一请求最多一次正式接受；丢失回执后查询原身份，未知不得当未提交。备份及恢复覆盖权威资产、控制、事务、证明和必要内容。

### 5.5 Incremental transfer and workspace

固定版本物化、按需历史、增量 checkout、增量提交；首期优先资产级变更和授权范围内的内容复用，不复制全量版本域，不提前建设内容内部 delta compression。传输可以分阶段，只有最终原子事务才产生正式历史。暂存未接受内容必须隔离，不能凭 hash 绕过权限；缓存可重建，正在使用的固定快照不得被悄然刷新。

### 5.6 CLI, remote authority and security

本地 CLI 与远端可信执行边界分离。命令应提供初始化/管理、版本读取、checkout、diff、log、show、commit、receipt、verify 等能力，命令名仅为候选。

推荐高层候选：SSH 优先、复用 OpenSSH、按请求启动受控远端处理程序（无需独立常驻 Bead daemon），远端访问 PostgreSQL。本地不持数据库凭据，不开放任意 shell；具体协议、身份绑定、授权、隔离、资源限额和部署模型须 HLD/DD 验证。不强制照搬 Git push；正式 commit 在唯一权威端完成。

权限由真实主体及作用域确定，不由自报 CLI 模式决定。通用读、历史读、提交、控制更新和管理权限须可分离。

## 6. Architecture boundary

- Command Layer：唯一对外 CLI、版本化机器协议。
- Trusted Authority / Version & Transaction：通用权限、版本及条件检查、原子接受、幂等。
- History & Materialization：固定快照、历史查询、增量传输、内容缓存。
- Persistence：首期优先 PostgreSQL，复用成熟 ACID、WAL、索引、并发与恢复机制，不自研数据库。

存储技术、网络协议及具体实现属于后续 HLD 裁决，不因定义文档而视为已验证。

## 7. Non-goals

不实现业务本体、业务 Validator、Agent 推理/调度、审批策略、工作流、外部副作用原子性、通用数据库替代、通用大型附件平台、Git 兼容、分支合并/rebase、离线多主、对外 HTTP/RPC/MCP 接口或 SDK。避免为通用性无限扩大范围。

## 8. Reference applications

Phoenix Business 是首个真实需求来源和集成验收对象，不是 Bead 产品边界。另以 Agent 长期记忆、知识库版本管理的合成场景验证通用性。

Phoenix Business 映射：Tenant → Namespace；Customer → Version Domain；经营对象 → Asset；Acceptance → 应用事务元数据；FactRef/历史证据 → 精确历史引用；Run/STOP/来源占用 → 通用条件及控制状态。

Agent 自主读取授权快照及历史、准备候选；Harness 负责业务合法性、授权、审核及构造正式事务，使用 CLI 提交；Bead 负责通用访问控制、条件校验及原子持久化。Agent 不获得权威写入凭据，不得因 CLI 可用而扩大历史读取范围。Bead 不直接依赖 Phoenix Business 代码或本体。

## 9. Success criteria

历史完整、历史快照精确、内部效果原子、独立版本域、并发和故障下不重复或非法覆盖、CLI 契约稳定、授权隔离、三领域适用性、可量化的 Phoenix Business 设计简化。正确性及安全优先于性能；具体指标、规模、数据集和故障注入验收预注册于后续阶段。

## 10. Development governance

按 [研发路线](docs/ROADMAP.md) 阶段推进。系统需求规格须与 Phoenix Business 进行正式联合评审并获得确认后才进入 HLD。保留当前 Git 参考设计及其安全验收要求；不把预期能力当已实现。Bead 独立验证通过后再修订 Phoenix Business 架构。

**Bead — Every change, connected.**
