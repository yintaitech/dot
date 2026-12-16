# Dot · System Definition

> **2026-12-16 · Repo-Local-01 V0.2 (G-RL OPEN).** Repository independently exists with zero to N Strands; local instance owns .dot and Client trust is separate. Strand name is the exact valid unique first-level directory name within Repo. Whole Clone is initialization only; on-demand checkout and single-Strand update/commit. Add enrolls one directory/Genesis (not staging), original terminal recoverable, known permanent failure safely releases path. No whole-Repo update/batch writes or cross-Strand transactions; six concepts and authority unchanged. See [current candidate](docs/dd/Repo-Local-01.md). Prior contradictory local-layout/CLI text and old performance results are historical. No implementation or scale authorization.

Version: V1.3 — Repository authorization amendment candidate
Status: Owner confirmed repository-level two-role authorization on 2026-12-15. Independent review pending. V1.2 recovery amendment remains historical and all unrelated guarantees are retained.

## 1. Mission

命名灵感来自 Steve Jobs 的 Connecting the dots。每一次正式接受的状态变化都是历史中的一个点，Dot 将这些点连接为可信的连续历史。这是品牌寓意，不新增领域概念。

**Git for code. Dot for state.**

**Every change, connected.**

让每一次变化，成为连续历史的一部分。

Dot 将状态变化可靠、完整、可追溯地串联起来，使应用能够理解过去、恢复历史、识别变化，并在明确的事务边界内持续演进。

让历史成为受管理状态的原生属性，而非每个应用必须自行建设的附加系统。让应用专注当前状态与领域逻辑，同时为未来的评估、学习和改进保留可靠的历史基础。

## 2. Definition

**负责人已确认的产品定位（2026-12-14）：让应用以管理普通文件的方式管理具有完整历史的业务资产，而不必自行设计版本管理、原子提交和历史恢复机制。**

产品成功标准：获得可靠的已接受历史，其应用研发和维护复杂度尽可能接近仅维护当前状态的普通文件系统。文件化体验、历史原生化、可信提交和业务无关性作为需求取舍原则。完整历史不包含每次本地临时编辑；修改原因由应用提供，不由 Dot 推断。

Dot 是面向 AI 的版本化资产管理系统（Versioned Asset Management for AI），在技术上是面向持久化状态的通用事务型版本控制系统（Transactional Version Control System, TVCS）。它为具有稳定身份的资产提供独立版本控制、原子事务、不可变历史、精确引用、快照、变化查询及完整性验证能力。支持在有效访问权限和版本约束下，原子接受同一 Strand 内多个资产的变化。

Dot 以 AI Agent 持续产生、修改和积累的资产为首要使用场景，为其持续学习和演进保留可靠历史；核心模型不依赖特定 Agent 框架或应用。Dot 独立于具体应用领域、数据表达形式及开发语言，统一管理需要版本控制的结构化数据、文本和普通文件（包括支持范围内的二进制内容），通过统一的命令行接口提供标准化的存储、版本控制与事务能力。不需要版本历史的不可变事实、追加日志和运行数据库可由应用独立存储；首期不提供专用不可变或非版本化资产存储。

Dot 对外仅提供 `dot` CLI，面向 AI Agent、可信宿主、人、脚本和应用；不提供对外 HTTP/RPC API、MCP Server 或应用集成 SDK。CLI 并不排斥远程服务端或内部通信协议。

## 3. Design principles

- **Minimal Application Burden**：应用应能以低复杂度接入版本控制，而不必为了追溯已接受变化而重构领域模型、维护重复的历史表或自行协调历史持久化。应用仍负责选择受管理资产、接受边界及领域合法性。
- **Minimal Core Model**：仅将用户理解、组织、修改和追溯资产所必需的概念定义为产品核心模型。系统能力不预设必须通过独立对象实现；具体内部对象、控制机制及数据结构由需求和技术设计确定。
- **History as a First-Class Citizen**：正式接受的事务及资产版本具有稳定身份，其变化可追溯；不能普通改写或丢弃历史。治理性删除/迁移须另有明确可信流程。
- **State as Versioned Assets**：资产身份与内容、路径、物理存储及版本独立；未变化资产无需生成新版本。
- **Transaction as the Atomic Boundary**：权威端自动核验 Dot 写入权限、基准版本及存储完整性；同一 Strand 内的资产变化、版本推进、事务元数据及可持久查询的接受结果保持原子一致，完整性可验证。
- **Independent Strands**：各 Strand 独立演进；其他 Strand 的变化不构成本 Strand 的版本冲突。应用负责跨 Strand 的业务协调。
- **Unified Asset Management**：不同类型、不同大小的受管理资产（包括结构化数据、文本、普通文档、图片及支持范围内的二进制文件）遵循统一的存储、身份、版本、引用、访问与事务契约。应用不必按内容类型、大小或物理存储方式分别建设资产管理机制。具体支持范围及容量限制由系统需求规格确定。
- **Storage and Representation Separation**：JSON、Markdown、文件及其他字节内容可作为资产表达；本地视图不是第二权威。
- **Infrastructure without Domain Semantics**：应用决定变化的业务合法性；Dot 强制执行自身存储契约、访问权限与版本约束，不承担应用业务授权、外部状态、跨 Strand 依赖、共享资源唯一性或领域一致性。应用控制信息可作为普通资产管理，Dot 不解释其含义。
- **CLI Only**：稳定、非交互、可机器读取的命令契约；支持标准输入、文件/流、JSON 输出、明确退出码及协议版本；诊断与正式结果分离。
- **Single Authority**：一个权威存储范围只有一个正式接受权威；每个 Strand 具有自己的唯一正式版本历史。单一权威不要求所有 Strand 共用版本序列。本地可离线准备候选，不支持离线多主正式接受。
- **Local Workspace, Authoritative Commit**：AI Agent 与应用可以在本地工作空间使用普通文件和工具读取、修改及准备候选变化，包括离线编辑。本地工作空间不是独立版本权威，本地修改或候选准备不产生正式 Asset Version 或 Revision。正式提交由权威端接受，一次提交操作即可完成权威接受，无需先建立本地正式提交再执行独立 Push。
- **Incremental by Design**：增量传输和存储，完整逻辑历史、一致快照、原子接受。

## 4. Core model

| 概念 | 通用定义 |
|---|---|
| Repository | 统一资产管理空间；定义数据隔离、管理及权限的上层边界，可包含多个独立 Strand |
| Strand | Repository 内独立演进的资产集合与版本控制边界，具有独立版本历史及当前版本；将一次次已接受的变化串联为连续历史 |
| Asset | 具有稳定身份的版本化数据单元，可包含结构化数据、普通文件或支持范围内的二进制内容 |
| Asset Version | 单个 Asset 的已接受版本，包含其不可变内容及版本身份，可被精确引用 |
| Revision | Strand 的已接受整体状态版本，确定该版本下的资产及其 Asset Version |
| Transaction | 一组有稳定身份、可追溯且原子接受的资产变化；首期限定于一个 Strand，可附带事务元数据 |

Repository、Strand、Asset 与 Transaction 分别定义统一管理边界、独立版本控制边界、最小版本化数据单元与原子状态变化边界。Repository 本身不要求共享一条版本历史；简单应用可仅使用一个 Repository 和一个默认 Strand。Strand 不是分支，不要求与其他 Strand 共享历史祖先或合并。首期不支持同一事务修改多个 Strand 或跨 Repository 资产写入；跨 Strand 业务依赖与共享约束由应用负责。

每次接受改变 Strand 状态的事务时，形成新的 Revision；仅实际发生版本化变化的资产产生新的 Asset Version，未变化资产沿用已有版本。一个 Revision 不要求重复保存所有资产内容。资产版本与事务均可精确追溯；历史快照是指定 Revision 的完整逻辑视图，变化是事务的内容及结果。六个概念是产品语义，不是物理存储结构，也不规定每个概念必须对应独立持久化对象。

内容存储、变化追踪、历史快照、精确引用、原子事务、事务结果查询和完整性验证属于产品能力。其实现是否需要独立对象，由 SRS 与后续设计裁决。具体 ID、父链、审计序列及版本推进策略同样留待后续裁决。不能用物理存储位置或内容摘要替代资产身份。不同 Strand 不共享版本基线。

## 5. Required capability directions

以下是系统定义层的能力方向；规范化需求、优先级、验收口径由 SRS 确定。

### 5.1 Versions and history

独立 Strand；稳定资产身份；新增、修改、逻辑删除；查询资产版本、Strand Revision、事务及其变化；精确引用和解析资产、资产版本、Revision 与事务；获取指定 Revision 的完整历史快照及版本差异（Diff）。历史状态不得被当前状态替代；未变化内容可复用。历史范围是被纳入正式接受事务的变化，不承诺记录每次本地临时写入；应用可以随事务保存来源、理由、证据和结果等元数据，供后续评估与学习。Dot 不自动推断这些语义。

### 5.2 Unified atomic transaction

一次正式提交操作原子接受同一 Strand 内的多个资产变化。Dot 自动识别工作空间基准 Revision 与候选变化（首期完整 Strand 工作区，自动提交全部有效变化，不支持部分选择），可信调用方在正式接受前可取得固定基准、完整工作区清单与冻结候选的实际差异及准确输入绑定；提交须与绑定一致，否则整笔拒绝，不需要独立远端预提交事务。权威端核验有效 Dot 写入权限、基准版本及存储完整性；资产变化、版本推进、事务元数据和持久可查询的接受结果须原子一致。拒绝不得部分生效。调用者无需构造通用条件表达式、显式资产依赖集合或独立控制状态描述，不得用多次命令拼接原子性。应用自行负责业务授权、外部状态变化、跨 Strand 依赖及共享唯一性/占用等业务协调；Dot 不保证这些外部状态与其资产提交原子生效。具体存储机制由后续设计决定。

### 5.3 Concurrency and conflicts

不同 Strand 独立演进。首期需求候选采用 Strand 基准 Revision 检查，拒绝过期提交，不自动合并或擅自覆盖；具体冲突粒度须在 SRS 中确认。可重试基础设施失败、版本冲突与结果未知应明确区分。

### 5.4 Integrity, idempotency and recovery

Dot 应支持内容复用，并能验证资产内容、已接受事务及历史记录的完整性与一致性，识别内容损坏、历史缺失以及不符合契约的修改；具体验证机制、信任边界及所需验证材料由后续需求和设计确定，普通不可变历史不等于防特权管理员篡改。事务结果应持久、可查询，并可关联实际接受的变化与版本；稳定请求身份与实际输入绑定，同一请求最多一次正式接受。响应丢失后查询原请求身份，未知不得当未提交；查询结果须明确区分已接受、明确未接受及未知状态。明确未接受是安全终局，迟到的原请求不得再接受；查无记录不是终局。提供权威安全解析途径，无法确定则保持未知及相关写入隔离。原请求键由 Repository、Strand、可信 SSH 主体和 Request ID 组成；result 只读，resolve 才可建立不可接受终局。Write 仅可查询/解析自己的请求，Admin 可在授权范围明确指定原始主体。未送达请求可建立无候选输入绑定的永久终局屏障，迟到同键永不能接受；已有输入绑定不得被覆盖。备份及恢复覆盖完整权威状态、历史、事务结果及必要的完整性验证信息。旧备份恢复不得复活撤销权限、重复接受旧请求或掩盖历史缺口；正常运行及可信连续恢复保持原请求终局、引用与连续历史。灾难时无法证明完整连续性，可由负责人明确批准受控损失恢复：隔离旧权威、验证可用一致数据、重验现行授权、建立独立的新权威历史命名空间与基线。旧结果未知仍未知，旧请求/引用不可自动改绑，新经营不重放旧动作。无法满足隔离、完整性或当前授权时仍禁止不安全访问。不得因结果查询或完整性验证能力而预设独立 Receipt 或 Proof 对象。

### 5.5 Incremental transfer and workspace

支持以普通文件和现有本地工具读取固定快照、准备候选并以低摩擦方式提交。本地工作空间保留明确的基准版本及候选变化；可离线准备，但离线候选不属于正式历史。可信提交主体、明确的变更范围及基准版本仍不可省略；常规工作空间提交无需调用者手动填写版本或业务条件。固定版本完整工作区物化、精确历史读取、资产级增量 update/commit；Dot 管理完整基准清单。仅完整可信扫描可推导删除；不完整 checkout、读取失败或清单不可信必须拒绝。自动识别并默认提交所有有效新增、修改、删除，不设用户可见文件暂存区、文件级 add/rm 或选择性提交；Repo-Local-01 V0.2 候选新增目录级 Add，仅建立独立 Strand 管理关系，不生成业务提交；同仓 Strand 名称唯一且等于一级目录名；全仓 Clone 仅初始化，之后按需单 Strand Checkout、Update、Commit，禁止全仓 Update。支持 .dotignore 忽略未纳管文件；根规则文件自身版本化及已纳管文件不受忽略规则影响为候选细节；规则变化使原忽略文件进入候选时明确提示路径，提交仍包含全部有效变化。部分工作区与资产级授权延期。优先传输实际需要的内容和变化，在授权范围内复用已存在的内容；避免重复复制整个 Strand，但首次或必要的完整物化仍受支持范围约束。首期增量以资产为粒度；文件内部增量、分块级去重及断点续传不作为首期要求。具体实现由后续需求与设计确定。一次正式提交操作应完成所需内容传输及权威端事务接受，无需调用者另行执行 Push。内部传输可以分阶段，但内容上传完成、候选暂存或请求送达均不代表事务已接受。只有权威端最终原子接受才产生正式历史；明确拒绝不得产生正式版本，本地候选应保留供调用者处理。提交成功仅表示权威端已正式接受；若响应丢失或结果不明，应按原请求身份查询，不得将未知视为拒绝或盲目重复提交。暂存未接受内容必须隔离，不能凭内容摘要或引用绕过权限；缓存可重建，正在使用的固定快照不得被悄然刷新。

### 5.6 Unified asset storage and access

统一管理支持范围内需版本化的结构化及非结构化资产；支持内容的保存、读取、下载及精确历史版本访问。不同类型及大小的受管理资产均可纳入同一正式事务，遵循一致的版本、引用、权限及完整性保证。应用无需另行管理物理存储位置。首期优先大量小资产与普通文件；SRS 确定能力边界与安全契约；具体容量、资源、性能与工程指标由后续设计及实测确定。可按大小选择小文件与普通文件的内部存储策略，不按扩展名划分，不改变资产契约；阈值与具体实现由 HLD 和实测裁决。超大文件专项优化暂缓。

### 5.7 CLI, remote authority and security

本地 CLI 与远端可信执行边界分离。命令应覆盖初始化与管理、资产及版本读取、固定快照获取、变化与历史查询、原子事务提交、事务结果查询及完整性验证；具体命令命名及交互契约由后续需求与设计确定。

远程访问应通过受控协议进入权威端；远程客户端不持有底层数据库凭据，不获得任意命令执行能力。身份绑定、授权、隔离、传输协议和部署方式由架构设计明确。正式提交在唯一权威端完成，本地只准备候选；本地工作、候选选择、正式提交与获取最新状态的具体 CLI 命令及交互方式由 SRS 与后续设计确定，不引入 Git 式本地正式提交后再 Push 的必经流程。

固定历史视图的完整读取以持续有效授权为前提；新版本不改变固定读取，失权安全终止。权限由真实主体及作用域确定。Repository 为最小数据授权边界，仅 Repository Operator（经营者）和 Repository Admin（管理员）两角色；Operator 可读取及写入仓库全部现有/未来 Strand、创建 Strand、查询/解析自己请求；Admin 继承 Operator，并管理仓库授权及查询/解析仓库内他人请求。Admin 不得通过远端命令自降级或自撤权；可由另一 Admin 执行管理权移交，可信离线灾难恢复不受此限制。无 Strand 或资产粒度 ACL，默认拒绝，跨仓库不继承。Strand 仍为历史、工作区及原子事务单位。无独立 History、Commit、Resolve 或结果披露权限配置。单命令固定视图和有界流式输出保留，应用后台分页、游标、跨请求续读延期。Dot 有效授权不等同于应用业务授权。

## 6. Architecture boundary

- Command Layer：唯一对外 CLI、版本化机器协议。
- Trusted Authority / Version & Transaction：Dot 权限、版本及完整性检查、原子接受、幂等。
- History & Materialization：固定快照、历史查询、增量传输、内容缓存。
- Persistence：复用成熟事务存储引擎提供的原子性、隔离、索引、并发控制与恢复机制，不自研通用数据库。

存储技术由 HLD 确定；HD-07 已确认同一可执行程序经受限 SSH 按需启动远端 dot serve，以 stdin/stdout 版本化内部协议通信。首期 PostgreSQL 单库为 HLD 评审认可方案，无常驻 Dot 服务；不代表工程验证。

## 7. Non-goals

Dot 不承担应用领域建模、规则校验、业务审批、任务调度、工作流、学习算法、模型训练或外部副作用的原子执行；Dot 专注于版本化资产管理，不以替代通用数据库或通用存储系统为目标。首期不提供应用 SDK、独立对外 HTTP/RPC/MCP 接口、离线多主写入、自动分支合并、跨 Strand 原子资产写入或通用条件事务（含自定义状态条件、跨 Strand 依赖校验、共享业务约束及独立控制状态管理）。

## 8. Success criteria

完整保留已接受历史，精确恢复历史快照；保证内部事务效果原子生效、Strand 独立演进、并发与故障下不重复或非法覆盖。CLI 契约应稳定，本地候选与正式历史的隔离、无需独立 Push 的权威提交、拒绝后候选保留及未知结果处理须得到验证；权限隔离、自动基准版本检查、单 Strand 原子事务、事务结果查询及历史完整性可独立验证，多个不同领域的参考场景应能使用同一组通用原语，无需修改核心模型。应用接入成本也是核心验收维度：以原本仅维护当前状态的参考应用为基线，验证可在不增加专用历史模型及双重权威的前提下获得完整的已接受变化历史，并可按授权提取长期演进数据、重建历史状态。核心架构价值是使应用、Agent 和领域模型重构仍可复用同一历史基础设施，不重复设计版本及恢复机制。量化接入成本、A/B/C 对照和经济回报可在实际需要时另行评估，不作为需求架构门禁；未经实测不声称具体降幅。统一资产管理亦须得到验证：支持范围内不同类型及大小的版本化资产能够共同纳入正式事务，并以统一契约精确读取其当前及历史内容，无需应用按大小区分版本化资产的操作流程。能力范围由需求规格确定，具体容量和性能指标按后续实际需要设计和验证。正确性及安全优先于性能。

## 9. Design discipline

先定义系统语义，再选择技术实现；优先复用成熟基础设施，以可复现的测试、故障注入和实际场景验证能力。未验证的目标能力不得表述为已实现保证。项目不以任何特定应用的内部架构、研发授权或上线计划定义自身。

**Dot — Every change, connected.**

## Initial CLI scope-change note

V1.1 approved baseline preserves six concepts and core guarantees; SRS V0.9 has 39 Must + H07 Deferred. Original V1.0/V0.7 at e9922c0 is retained for historical traceability. The owner approved PR #3 on 2026-12-14. No implementation or backend readiness claimed.

## Limited recovery-policy amendment (V1.2 candidate, 2026-12-14)

This proposal changes only the disaster exception to continuous history, idempotence and pending isolation: routine managed database operation trusts the provider; normal ACID and original-key recovery remain unchanged. A loss/uncertain continuity restart requires explicit approved independent authority lineage and preserved gap/unknown facts; it is never a continuous successor or a fabricated original terminal. Exact references are qualified by logical authority namespace plus existing scoped identities. Historical promises apply within intact lineage; lost original references return unavailable, never substitute new bytes. Six concepts unchanged, no extra proof service. V1.1 remains approved until targeted joint approval.


## Joint limited recovery-policy approval (2026-12-14)

Owner confirmed joint re-review passed and authorized freezing Dot PR #9 reviewed technical head `c4f7efa778115d3432c6e5e8a05cbf15bd324f3c` and Business PR #24 reviewed technical head `4335c9dea55837650b03c094ca56889d42e9b557`. Definition V1.2, SRS V0.10, HLD V0.4 and DD-01 V0.4 / DD-02 V0.5 / DD-03 V0.4 / DD-04 V0.2 approved as a single limited recovery-policy baseline. R01–R07 and P1-01/P2-01 closed at design level. P2-02 long-history measurements carried to DD-05, not executed. Earlier candidate/pending and previous-version status notes are historical; this decision controls current status. Normal acceptance, roles, exact input binding and history commitments unchanged except reviewed limited recovery policy. DD-05 next; G-DD OPEN. No implementation, paid testing, cloud provisioning, production or consumer DD authorization.
