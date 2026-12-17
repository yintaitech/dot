# Dot · System Requirements Specification

> **2026-12-16 · Repo-Local-01 V0.3 (G-RL OPEN; V0.2 scope retained).** BR-M01/AT-M01 require legal zero members, exact unique Strand name/direct directory, explicit Clone/Init and Add. BR-W01/AT-W01 one managed target, no implicit add/update or staging; no unspecified root Update/Commit. BR-W04/AT-W04 single state known_head, advancing current HEAD contains exact previous seq+Revision in validated prefix, durable READY gates ordinary operations, exact recovery of positive and permanently rejected Add receipts, no reset published state. BR-T07/T08 unchanged business keys; BR-A01–06 fresh auth; BR-I03 continuous authority only. T01–24 unexecuted; 39 Must retained. See [current candidate](../dd/Repo-Local-01.md). Prior contradictory local-layout/CLI text and old performance results are historical. No implementation or scale authorization.

Version: V0.11 — Repository authorization amendment candidate
Status: Owner confirmed repository-level Admin/Operator roles on 2026-12-15; independent review pending. Prior V0.10 recovery amendment and other frozen requirements retained. 39 Must; no new formal credit.
Definition source: approved Definition V1.0 / Roadmap V0.10 at e9922c0; this PR proposes [Definition V1.1](../../DEFINITION.md) and [Roadmap V0.11](../ROADMAP.md); previous merged Definition V0.11 / Roadmap V0.7 at `4cd9026050721cb822369389ab6ab2e6b9253e39`. §§5–8 preserve historical decisions; §§9–10 record the proposed scope change, overriding the historical scope for this candidate only.

## 1. Purpose and boundaries

Dot 是面向 AI 的版本化资产管理系统（TVCS）。本 SRS 将产品定义转化为可验收的通用需求，面向 AI Agent、可信宿主、应用及只读浏览方。六个产品核心概念为 Repository、Strand、Asset、Asset Version、Revision、Transaction。能力不是必须存在的独立对象。不规定数据库、网络协议、物理存储、CLI 命令名、并发算法、数据结构或实现语言。

负责人已确认产品定位：让应用以管理普通文件的方式管理具有完整历史的业务资产，而不必自行设计版本管理、原子提交和历史恢复机制。其余修订仍为候选。

本轮仅形成通用需求候选；消费者专属来源及映射保存在相应私有项目。真实应用完整需求及独立评审尚未闭合。任何工程实施、正式预算、生产数据、部署或 HLD 进入均另行批准。

## 2. Requirements conventions

Must = 首期强制需求（V0.9 已批准）；Deferred = 延期、保留编号和历史验收断言，不计首期验收；Review = 需 G-SRS 裁决的范围，不可视为已支持；Retired = 已移出范围的历史编号，不作为验收需求，不得复用。需求编号稳定；修改语义须留记录，删除不得复用编号。下表每条均具备来源（Definition 章节）、候选优先级、约束与可验证验收断言。正式证据使用 `AT-<需求ID去掉BR->`；验收断言是 oracle 目标而非已执行测试。具体测试矩阵、环境及数字指标在后续规格中冻结。

### Common semantics

- 正式历史仅由唯一权威接受形成。候选、上传完成、局部持久化和未知结果均不能证明已接受。
- 同一固定 Revision 的读取语义不可因并发变化而漂移；授权撤销可阻断读取，不得以固定版本作为权限豁免。
- 对不存在与无权访问的可观察信息按最小披露原则处理；不得承诺向无权主体区分受保护目标存在性。可诊断结果仅在授权允许时细分。
- 原子接受覆盖同一 Strand 的资产变化及正式结果。Dot 自动检查自身访问权限、基准 Revision 与存储完整性；应用负责业务授权、外部状态、跨 Strand 依赖、共享唯一性/占用以及外部副作用，不由 Dot 执行通用条件。
- 非目标：自动分支合并、离线多主正式写、公开 SDK/API/MCP、通用数据库替代、业务流程、模型训练或学习算法。首期不支持同一事务跨 Strand 原子修改资产（包括跨 Repository 写入）、通用条件表达式、独立控制状态管理、跨 Strand 依赖校验或共享业务约束。治理性删除与冲突粒度的具体规格仍需确认，不静默放宽。

## 3. Approved initial CLI requirements

### M · 资产与版本模型

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-M01 | Must | §4; §5.1 | **Repository 与 Strand**：提供创建、识别、管理与按授权列举 Repository/Strand 的能力；每个 Strand 具有独立当前 Revision 和唯一正式版本历史；管理范围与版本边界分离。Repo-Local-01 V0.2 候选：Repository 可有零 Strand、独立可初始化；同仓 Strand 名称唯一且是合法一级目录名，直接绑定稳定 ID。Add 一目录原子创建远端 Strand/Genesis，恢复原请求；已确认永久拒绝安全释放占位。 | AT-M01：空 Repo 可 Clone/Init；在两个 Repo 中创建同名合法 Strand 成功，同仓重名/非法名称 DB 拒绝，目录名字精确对应；后续按需 Checkout/单 Strand 更新，授权外范围不可发现。 |
| BR-M02 | Must | §3; §4 | **稳定资产身份**：身份独立于路径、内容与物理位置；修改保留身份；逻辑删除后同路径新建为新身份，原引用不变。首期不自动推断改名或提供专用改名操作；显式删除与新建是不同身份。 | AT-M02：相同内容不同身份；修改与改回各自版本；删除后同路径重建不复用旧身份；未支持改名明确拒绝，普通路径变化不自动识别为改名。 |
| BR-M03 | Must | §4; §5.1 | **独立资产版本**：已接受的 Asset Version 具有精确身份与不可变内容；实际版本化变化生成新版本，未变化资产沿用原版本；版本身份不是内容摘要。 | AT-M03：A/B 初始 V1，修改 A 后 A 为新版本且 B 沿用 V1；读取旧 A 返回原字节。 |
| BR-M04 | Must | §4; §5.1 | **Strand Revision**：每次接受改变 Strand 状态的事务产生对应 Revision；Revision 确定完整逻辑资产集合及对应版本；不强制复制全部内容。 | AT-M04：连续三次事务后逐一重建三个状态，与独立预期一致；拒绝事务不推进。 |
| BR-M05 | Must | §3; §5.1 | **逻辑删除与历史**：支持新增、修改、逻辑删除；删除后当前视图不再把资产作为活跃项，获授权历史读取仍能定位此前版本；治理性物理删除另行定义，不能伪造历史。 | AT-M05：删除后当前列表不含该活跃项，旧 Revision 中仍可读取；普通写权限不能修改过去。 |
| BR-M06 | Must | §3; §5.6 | **统一内容管理**：支持范围内需版本化的结构化数据、文本、一般文件与二进制内容使用同一身份、版本、访问及事务契约；不提供独立不可变或非版本化资产存储；Dot 不解释业务语义；在声明支持范围内保留准确内容。 | AT-M06：单次事务提交 JSON、Markdown、二进制；下载逐字节比较；任何一个不可接受则整组不接受。 |
| BR-M07 | Must | §3; §4; §9 | **最小核心模型**：产品以六个核心概念表达；内容、变化、快照、引用、原子事务、结果与完整性均为能力，不要求使用者管理相应独立对象；不要求业务模型或历史表重构。 | AT-M07：同一 CLI/原语支持三个场景，无新增领域专用核心类型；对照当前状态应用集成。 |

### H · 读取、历史与引用

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-H01 | Must | §5.1; §5.7 | **授权发现与目录**：CLI 列举获权 Repository/Strand、当前 Revision、固定 Revision 的完整资产目录及版本身份；Strand 内无资产级隐藏或部分可见。无需应用后台浏览接口。 | AT-H01：不同 Repository 权限主体所得目录严格符合授权；获权完整目录与 oracle 一致；未授权存在性不泄漏。 |
| BR-H02 | Must | §5.1; §5.6 | **精确内容获取**：支持按稳定身份读取当前或指定历史版本内容、下载及可用元数据；返回实际版本身份；不可用、损坏、拒绝不得回退到当前或空内容。 | AT-H02：提交新版本后取旧版，逐字节相同；注入缺失、损坏与拒绝得到明确安全结果。 |
| BR-H03 | Must | §4; §5.1 | **精确引用**：可精确引用并解析资产、资产版本、Revision、已接受 Transaction；引用的含义不随新提交改变；引用由可信逻辑权威命名空间与既有作用域身份共同限定，受控损失新基线不自动解析旧引用；不能用引用绕过授权。 | AT-H03：旧引用在更新/删除后解析原目标；错误作用域、未授权与不存在不能泄漏受保护信息。 |
| BR-H04 | Must | §5.1; §5.5 | **固定快照**：单命令固定 Revision 的一致逻辑视图，精确读取当前或历史路径/版本；Operator/Admin 同时授权仓库内所有 Strand 的当前及历史内容。其他提交不改变固定视图，失权停止后续输出，不换版、不假空、不将截断当完整。 | AT-H04：Operator 读取 R1 时远端推进 R2，持续获权 则完整 R1；撤权于下个输出检查边界停止；缺失/中断不换版或报告完整。 |
| BR-H05 | Must | §5.1 | **事务与历史查询**：查询已接受事务、Revision、受影响资产版本、实际变化与顺序关系；未接受候选不进入正式历史；应用提供的来源、理由、证据与结果元数据如实保存且可授权检索。 | AT-H05：三次提交加一次拒绝，历史只含三次接受；元数据与对应事务一致，缺失标为缺失。 |
| BR-H06 | Must | §5.1 | **差异**：支持获权 Revision 或 Asset Version 的实际新增、修改、删除、不变；不支持内容级比较时明确说明。正式接受前，Dot 提供完整工作区固定基准与冻结候选的机器可读实际差异、原身份/版本、准确新内容绑定；不完整/不可判定不得冒充完整。无部分选定范围，不产生正式历史。 | AT-H06：完整工作区 A 改 B 删 C 增 D 不变，预览准确且不推进历史；新输入须重新冻结审核；不可信扫描或不完整工作区拒绝；跨 Strand 不泄漏。 |
| BR-H07 | Deferred | §5.5; §5.7 | **延期：有界增量查询（分页/跨请求续读）**。保留 V0.7 的固定视图分页、稳定续读和授权重验要求及编号，待应用后台实际需要再设计；首期不支持游标、跨请求会话或分页协议。CLI 单次命令固定视图、限量及流式输出检查由 H04/A03/A06 保留，不是 H07 已实现。 | AT-H07（延期，原 V0.7）：100 项分页、并发新版本、历史授权持续/撤销、仅当前读、无效续读及截断区别；完整授权集合对照 oracle。 |

### T · 原子事务、版本检查与并发

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-T01 | Must | §3; §5.2; §5.5 | **唯一权威提交**：本地编辑及候选无正式版本；一次正式 CLI 提交完成所需传输与权威端接受，无独立 Push 必经步骤；成功仅表示权威端已接受。 | AT-T01：离线编辑与上传中断不产生历史；一次成功提交产生正式变化，明确拒绝无版本推进且候选保留。 |
| BR-T02 | Must | §3; §5.2 | **原子接受**：同一 Strand 多资产变更、版本推进、元数据与持久接受结果具备统一原子语义；不能出现内容或结果只部分正式生效。 对提交前已识别并绑定的冻结输入，权威接受的基准、范围、资产变化及准确内容与该输入一致；元数据及证据亦绑定实际提交输入。核验不符、基准过期或授权失败整笔拒绝；不得偷偷换用实时工作区。无需远端预提交事务或第二接受权威。 | AT-T02：分别在内容准备、权限与版本核验、接受边界、响应前注入故障；恢复后权威状态为完整旧态或完整新态。 对已绑定差异和实际接受集合逐项核对（含版本前值、内容、删除/新增身份）；候选被替换、范围或元数据改变、并发基准推进及撤权均不得接受未绑定变化。 |
| BR-T03 | Must | §3; §5.2; §5.3; Q02 | **自动基准版本检查**：工作空间保存固定基准 Revision，常规提交无需调用者手动构造版本条件或依赖集合；权威端在接受边界核验 Dot 写权限、版本及完整性。首期采用同 Strand 基准 Revision 一致性检查作为候选方案，过期基准不得静默覆盖。 | AT-T03：常规提交无显式条件参数；有效基准及授权可接受，过期基准、损坏内容及失效 Dot 权限不得产生正式版本；并发核验与接受无失效窗口。 |
| BR-T06 | Must | §5.3 | **独立并发**：不同 Strand 独立推进，不受其他 Strand 的业务内容或版本影响；同一 Strand 的过期基准不得静默覆盖；不自动合并。首期 Strand 级冲突检测为候选方案，待 Q01-B 确认。 | AT-T06：不同 Strand 的有效提交独立成功，即使内容相同也不触发业务唯一性检查；同一基准并发修改不同资产，按候选方案仅先接受者推进，后提交者收到版本冲突并保留候选；核验全部历史。 |
| BR-T07 | Must | §5.2; §5.4 | **事务身份与幂等**：完整请求键为 Repository ID、Strand ID、Principal ID、Request ID；主体由服务端可信身份映射确定，不能由提交者自报。已知请求绑定基准、内容、范围、元数据、证据等实际输入；绑定不一致拒绝且不改原结果。先识别原键终局，再检查新请求基准与空变化。未收到请求时形成的无输入绑定终局屏障永久禁止同键接受。结果按当前角色及归属检查；重启/可信连续恢复不允许旧键重放；BR-I03 的受控损失恢复使用独立权威命名空间，原键及冻结输入不得改绑或重放。 | AT-T07：不同主体同 Request ID 互不影响；原键重放在后续版本推进后返回原结果；输入各维度不符拒绝；无绑定屏障后的迟到请求永不接受；并发、重启、恢复、身份变更不重解释原键。 |
| BR-T08 | Must | §5.4; §5.5 | **结果与不确定性**：result 始终只读；Operator 仅查询/解析自己的完整请求键，Admin 可在对应仓库内明确指定原始主体查询/解析，无授权不可。ACCEPTED 返回原键、Transaction、Revision、基准及准确输入绑定；NOT_ACCEPTED 保证原键永久不可接受。获权 resolve 对从未到达的原键可建立无候选输入绑定的永久屏障，不伪造内容绑定；若已有绑定则保留。接受与解析按原键串行竞争，仅一个终局，已接受不可撤销。查无记录、超时、失权、拒绝解析或保留期不是终局；未知保留 pending。BR-I03 经批准退役旧权威并建立新命名空间时，旧 pending/未知记录隔离保留，不生成旧终局；新工作仅使用独立新基准及新键。现行角色、归属和作用域在有效边界核验，无权不改变终局、不泄漏。 | AT-T08：持久 pending 后发送前崩溃；result 查无返回未知；获权 resolve 建立无绑定屏障、同键迟到拒绝；接受与解析竞争、重启及恢复终局稳定。核对接受的原键和输入；本地解除无绑定屏障只需可信原键与不可接受终局；他人同号、Read、降级或越范围不可查/解析原请求，Admin 获权恢复。丢回执且本地日志失败可取原接受结果。 |
| BR-T09 | Must | §5.2; §7 | **应用责任边界**：Dot 只执行自身访问控制、存储契约、版本检查与原子接受；业务授权、外部状态协调、跨 Strand 依赖、共享业务约束、领域合法性及外部副作用由应用承担。应用可把控制信息作为普通 Asset 管理，Dot 不解释其语义。 | AT-T09：以普通资产保存不同领域的控制信息；Dot 不执行其中的业务规则或跨 Strand 唯一性；应用自行拦截业务非法候选，外部执行不被声称与 Dot 提交原子生效。 |
| BR-T10 | Must | §4; §5.2; Q01-A | **单 Strand 资产写入边界**：首期一个事务只能原子修改一个 Strand 的资产，不支持跨 Strand 或跨 Repository 资产写入。超出边界须明确拒绝，不得拆分为多次提交。跨 Strand 业务依赖与共享业务约束由应用负责（T09）；不限制按授权读取其他 Strand 或保存历史引用。 | AT-T10：同 Strand 多资产提交成功；尝试在一个事务中修改两个 Strand 的资产（同 Repository 及跨 Repository），均明确拒绝，无资产、Revision 或接受结果的部分生效。 |

### W · 工作空间与增量

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-W01 | Must | §3; §5.5 | **完整普通文件工作区**：一个工作区对应完整 Strand 及固定 Revision，Dot 管理保护的完整基准清单和身份/版本/摘要。仅完整可信扫描可推导删除；未完成 checkout、读错、清单损坏或扫描不确定时安全拒绝；默认自动识别并提交完整受管理工作区全部有效新增、修改和删除；不支持部分工作区、选择性提交、用户可见文件暂存区及文件级 add/rm；Repo-Local-01 V0.2 目录 Add 仅创建纳管关系。全仓 Clone 仅初始化；后续显式 Checkout 及单 Strand Update；根目录无目标 Update/Commit 拒绝，未纳管目录不得隐式创建或检出。支持 .dotignore 忽略未纳管文件；候选语义为根目录规则文件自身版本化、已纳管资产不因规则匹配而忽略或删除，规则无效/扫描不可信安全拒绝。规则变更或删除使原忽略的未纳管文件进入候选时，status/diff 与 commit 发送前提供机器可读路径提示，仍按全部有效变化冻结和审核，无强制交互或选择性提交。Dot 提供冻结候选实际差异和准确输入绑定，应用不自建扫描、映射或 Diff。 | AT-W01：完整 A 改 B 删 C 增；未完成 checkout 或扫描错误不能产生删除；明确空 Strand 与不完整工作区区分；双首次写竞争仅一接受；旧绑定不能接受改变的内容；忽略新文件不纳入变化，已纳管匹配规则的修改/删除仍识别，规则文件变化可追溯；移除/放宽规则使已有忽略文件重新纳入时提示具体路径，冻结后变化不进入旧绑定；无显式 add/rm，全部有效变化原子接受。 |
| BR-W02 | Must | §5.5 | **资产级增量**：首次物化完整 Strand；后续完整工作区更新及提交仅传所需变化或缺少的资产字节，保持完整逻辑视图及历史；授权隔离范围内复用，不要求文件内部增量或分块。 | AT-W02：只修改一项，核对无未变内容的重复传输（协议元数据除外），重建完整工作区与 oracle 相同。 |
| BR-W03 | Must | §5.5; §5.6 | **传输中断与普通文件**：支持范围内的文件可流式传输；内容传输可以分阶段；上传完成不等于接受；中断、资源超限、缺失内容或校验失败不得留下可见半提交；未接受内容按授权隔离。 | AT-W03：文本与普通二进制文件混合提交，分别中断上传及接受；验证历史、候选及授权隔离。 |
| BR-W04 | Must | §5.5 | **候选保护与本地恢复**：可信调用方冻结候选，Dot 提供准确绑定；提交不能以旧绑定接受新输入。发送前持久化可信主体完整请求键及冻结候选；未决状态跨重启保留，禁止同工作区 update 或不安全新提交，允许查看；原工作区终局后方可推进（未送达请求的可信无输入绑定屏障可解除 pending；接受必须核对原键及输入绑定）。BR-I03 灾难例外只允许隔离旧工作区，显式选择新权威并新建工作区；不得清除旧 pending、改绑或重放。脏工作区拒绝更新（仅忽略的未纳管文件不算脏）；更新不得覆盖冲突的忽略文件；更新中断可恢复到完整旧态或完整新态；远端接受而本地失败按原结果恢复，基准推进到实际接受版本且保留冻结后本地修改。拒绝保留候选，未知不视为拒绝。 | AT-W04：脏/未决更新拒绝；实际进程异常终止、持久化操作失败、丢回执、CLI 重启、终局后本地写失败；依照已批准 E6.0 R01 验证真实发布依赖顺序、缺失/颠倒屏障负例及恢复中再次中断；物理设备与缓存持久性资格验收归部署；原请求恢复不重复接受；接受 R2 后 live file 又修改且远端 R3，基准仍 R2，后续修改保持 dirty；旧绑定拒绝新内容/路径/元数据/证据；失败更新不留下混合基准；忽略文件与远端目标路径冲突则拒绝并保留；冻结规则或有效候选变化不得冒用旧绑定；发送前崩溃后无绑定屏障可恢复，未知或主体不匹配仍 pending。 |

### A · 权限与接口

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-A01 | Must | §3; §5.7 | **真实主体与作用域**：Repository 为最小授权边界，只有 Operator（经营者）和 Admin（管理员）；无 Strand 或资产 ACL。Operator 可发现、checkout/update、读取当前及历史、log/show/diff、commit 及 result/resolve 自己请求，并创建 Strand；所有现有和未来 Strand 均覆盖。Admin 继承 Operator、管理仓库授权及 result/resolve 仓库内他人请求；禁止自身降级或撤权，须由另一 Admin 操作，拒绝时不改变授权。可信离线恢复不受此限制。跨 Repo 不继承，默认拒绝。 | AT-A01：新版 P01–P10 验证全仓库读写及新建、权限变更、可信 SSH 主体、自/他人请求、同号隔离、无旧 Strand ACL、跨 Repo 拒绝。 |
| BR-A02 | Must | §5.7; §5.1 | **读取不泄漏**：按当前有效角色、作用域及请求归属检查发现、完整目录、历史、Diff、引用、下载、结果及缓存输出。Operator 不得读取其他主体未接受请求结果；获权历史事务元数据仍可读。越权不得经存在性、摘要、错误或缓存泄漏。 | AT-A02：存在/不存在的未获权 Repository/Strand/引用/请求不可区分受保护存在性；Operator 查他人请求拒绝，Admin 仅获权范围；跨范围摘要及缓存不绕过。 |
| BR-A03 | Must | §5.2; §5.7 | **授权变更、接受及流式顺序**：命令开始及每个有界输出批次前检查现行有效 Repository Operator/Admin（请求结果还须角色/归属）；HLD 最大 64 KiB 编码负载批次。固定 Revision 不因新提交切换权限或版本。撤权后禁止放行新批次，已放行/在途字节不可召回；中断无完整成功。提交、解析及授权管理在权威生效边界重验角色和范围。 | AT-A03：P06/P07/P09，固定读取中新提交不影响原视图；撤权停止新批次，撤销阻断全部远端读取和写入；Admin 降为 Operator 后保留自身经营但失去授权及他人请求恢复；测试竞争、缓存、终止标记和已放行字节边界。 |
| BR-A04 | Must | §2; §5.7 | **CLI 唯一外部接口**：外部集成通过版本化 CLI；机器可读结果、明确退出状态、非交互能力、标准输入/文件/流；诊断与正式结果分开；无外部 SDK/API/MCP 依赖。 | AT-A04：两个不同语言调用方及普通 shell 完成读写和结果查询；未知/拒绝/错误可程序化区分。 |
| BR-A05 | Must | §5.7; §6 | **远端可信边界**：支持受控远端权威访问；调用方无需底层数据库凭据或任意命令执行权限；可信提交和普通读取分离；协议、身份绑定及部署方式留待 HLD。 | AT-A05：读取者及提交者仅凭受支持权限操作；尝试越权写入和任意执行均被拒绝。 |
| BR-A06 | Must | §5.7; §8 | **可诊断与兼容**：授权范围内区分空结果、有效结果、不可访问/不可用、冲突、无效输入、可重试失败、完整性问题及未知结果；兼容版本和限制可发现，不泄漏秘密。 | AT-A06：契约测试覆盖每类结果与版本不兼容；机器结果可解析，诊断不混入数据或受保护信息。 |

### I · 完整性、恢复与生命周期

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-I01 | Must | §5.4; §8 | **完整性验证**：能验证资产内容、接受事务、版本关系与历史一致性，检测内容损坏及历史缺失；验证能力和信任边界必须明确，不预设 Proof 对象，不声称抗任意特权重写。 | AT-I01：对合成数据注入损坏、缺失、错误关联；验证工具报告问题，不静默返回成功。 |
| BR-I02 | Must | §5.4; §8 | **崩溃恢复**：恢复一致资产、历史及结果，保留终局防重放；不可确认则未知并隔离相关写入，直至安全解析；BR-I03 经批准退役旧权威后隔离旧请求，新命名空间可安全开始新工作但原未知不变；未接受候选不能成为正式历史。 | AT-I02：接受及终局解析各边界注入故障，依 E6.0 R02 实际隔离 PostgreSQL 非正常终止及同集群恢复（已持久提交丢回执、接受中断、Accept/Resolve 竞争），重启、迟到重放，对照独立 oracle，无重复、部分或终局后非法接受。 |
| BR-I03 | Must | §5.4; §8 | **备份恢复**：一致恢复点覆盖资产、历史、结果、终局保护、权限及验证信息；区分正常托管故障、完整连续恢复和受控损失恢复。正常运行信任存储提供方的逻辑连续性，不承诺任意灾难零损失。完整连续恢复前验证有效授权、结果连续性、引用身份及唯一权威；证据不足不得伪装连续恢复。灾难时负责人可明确接受已知或可能数据缺口，在旧权威有效隔离、可用备份完整性验证、现行授权重验、耐久记录缺口及恢复决定后，以新的独立逻辑权威命名空间开放新基线；旧未知、旧引用及旧 pending 隔离保留，不能改绑、伪造原终局或盲重放。无法确认隔离/当前授权/数据完整性则相关访问仍关闭。旧引用只返回原字节或明确不可用，不得绑定新内容。 | AT-I03：实际同集群正常及非正常重启按原键恢复（R02）；具体托管切换/PITR 归部署资格验收；备份后撤权、接受 X、拒绝 Y、旧引用建立，完整连续恢复核验 X/Y、权限、引用及唯一权威；缺连续证据不得按旧权威开放，但受控损失审批、有效隔离、完整性和当前授权通过后新命名空间可接受新工作，旧 X/Y 未知不伪造终局或重放、旧引用不漂移；缺批准/隔离/有效授权、损坏/混合备份拒绝。 |
| BR-I04 | Must | §3; §5.1; §5.4 | **历史治理**：普通使用不能改写或丢弃已接受历史，逻辑删除不影响获权历史读取。首期不要求专用存储归档、治理物理删除、迁移或自动历史淘汰；未支持操作明确拒绝。应用业务归档状态可作为普通资产变化。 | AT-I04：普通写不能改史；逻辑删除后获权读旧字节；未支持治理操作拒绝；业务归档状态只按普通版本管理。专用归档另行批准后验收。 |

### N · 非功能与可验收性

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-N01 | Must | §5.6; §8 | **支持边界**：实现须声明支持的普通文件、资产、事务及查询边界，超限安全拒绝，不承诺无限规模；具体容量、性能、资源和恢复时间留后续设计/实测，不构成 G-SRS 门槛。 | AT-N01：在声明支持范围内验证操作及增量复用，超限不部分接受；若后续制定规模指标则另行测试。 |
| BR-N02 | Must | §3; §8 | **低耦合与可复用性**：应用以普通文件及通用契约获得可靠历史，无需自建专用历史模型、第二接受权威、完整资产清单或正常路径逐文件远端 CLI；不同领域及应用重构可复用相同基础设施，领域语义仍归应用。 | AT-N02：静态审查职责和调用边界；后续以参考场景实际验证接入不引入上述重复机制。无需 A/B/C 工程对照、量化降幅或经济回报作为 G-SRS 条件。 |
| BR-N03 | Must | §3; §8 | **领域通用性**：至少三个独立合成场景复用同一核心模型与契约；无领域专属规则或学习算法植入；保留应用提供元数据。 | AT-N03：参考场景 S1–S3 使用同一契约完成正负例；对每个场景的领域规则保留在应用。 |
| BR-N04 | Must | §8; §9 | **可重复工程验收**：正确性与安全先于性能；所有 Must 要求必须有独立预期结果、正负例、实际证据和版本基线；故障注入、权限隔离及恢复测试不可由文档审查替代。 | AT-N04：固定输入、测试版本、环境、日志及 oracle；独立重跑结果；缺失证据不算通过。 |

## 4. Reference validation directions

G-SRS 审查架构合理性、独立复用价值、职责边界与安全契约；不要求冻结容量、吞吐、延迟、资源、RPO/RTO 数值或研发成本指标。以下是后续工程验证方向，不是当前必须执行的实验。

| Workload | Verification direction |
|---|---|
| W1 | 多资产原子接受、精确字节及历史，禁止部分、未授权及重复接受 |
| W2 | 普通文件混合提交、增量传输、中断和声明边界外安全失败 |
| W3 | CLI 固定历史读取、流式撤权及单资产变化不要求全量内容传输 |
| W4 | 不同 Strand 独立、同 Strand 冲突、丢响应、重启与旧备份安全恢复 |
| W5 | 同一通用契约适用于持续应用状态、长期记忆、知识库；应用重构不必重建版本系统，保持普通文件工作方式 |

性能和成本可在 HLD、实现及真实接入后按需要制定和测量；无需为证明架构方向先构建等价替代产品。未实测不宣称具体收益。

## 5. Historical G-SRS decisions and gate deliberation (V0.7; superseded in candidate by §§9–10)

| ID | Decision required | Required input |
|---|---|---|
| Q01 | Q01-A：首期跨 Strand 资产原子写入暂不支持（已确认）；Q01-B：Strand 级冲突检测为候选，待确认；Q01-C/D：no-op 与纯元数据提交语义待裁决。独立控制状态已移出范围，不再需要单独版本语义 | Consumer scenarios and precise positive/negative oracle; validate compatibility of the confirmed scope at G-SRS |
| Q02 | 已裁决：外部状态、跨 Strand 依赖和共享业务约束由应用负责；首期不提供通用条件事务或独立控制状态。 | G-SRS 核对消费者兼容性及应用保留责任；不得把未满足的业务断言视为已由 Dot 保证 |
| Q03 | Small/ordinary files, asset-level increment, logical deletion and historical access; numerical limits and storage layout deferred | Scope and semantic review |
| Q04 | Exact CLI read and in-flight revocation, result disclosure; V0.8 defers pagination/continuation | CLI security review; consumer backend requirements tracked separately |
| Q05 | Architecture suitability, low coupling and reuse; numerical performance/cost evaluation deferred | Review responsibility boundaries and reference scenarios |
| Q06 | Acceptance proof/trust scope, recovery-point semantics, idempotency retention and unknown-resolution contract | Failure and threat scenarios; no mandatory standalone objects |
| Q07 | Definition baseline version marker and full consumer traceability/dispositions | Owner confirmation, frozen source baselines, independent review |

### Recorded scope decision

Q01-A · 2026-12-14：负责人确认首期暂不支持跨 Strand 资产原子写入。BR-T10 改为明确的首期限制与拒绝验收要求。Q01-B/C/D 尚待确认。

Q02 · 2026-12-14：负责人明确外部状态和跨 Strand 共享约束由应用负责，批准同步精简 Definition 与 SRS。BR-T03 收敛为自动版本及 Dot 权限检查，BR-T04（共享约束）、BR-T05（独立相关状态原子性）退役，BR-T09/T10 明确边界。原 BR-T04/T05 及 AT-T04/T05 不再是首期需求/验收编号，保留历史追溯且不得复用。仅应用资产内容变化由 Dot 版本化；空提交与纯元数据的正式语义仍待 Q01 裁决。若消费者原有断言超出新边界，应由消费者设计解决并单独回归验证，不自动扩大 Dot 范围。

Q03 scope clarification · 2026-12-14: versioned assets only; no dedicated immutable append or mutable asset store. Prioritize many small assets and ordinary files, asset-level incremental transfer, ordinary transfer interruption safety and one authoritative commit after local edits. No initial GB-scale mandate, file-internal delta, chunk deduplication or chunk-resume requirement. Numeric capacity and performance targets are deferred, not G-SRS blockers. A representative consumer uses one fixed workspace and at most one accepted commit per execution; separate append-only evidence and operational state are application responsibilities. This does not prescribe an execution lifecycle for Dot or settle generic no-op/metadata-only semantics.

Joint-review revision: V0.4 addressed R1–R3; V0.5 addressed R1–R6. V0.6 records owner direction to simplify the gate to architecture and contract review; prior quantitative proposals superseded, not pending approval. All 40 Must and 2 retired IDs retained; remaining semantic decisions and independent review pending.

Initial joint review is with the reference application and independent reviewers; its own backend requires generic read capabilities. The deferred companion product is not a gate dependency.

G-SRS requires fixed source and candidate SHAs, review of all candidate requirements, closure of blocking Q decisions and coverage gaps, independent review, explicit consumer conclusions and owner approval. No HLD advance while open. A consumer implementation is not a gate prerequisite. See [reference scenarios](reference-scenarios.md), [traceability](traceability.md) and [gate status](../reviews/G-SRS.md).

## 6. Historical V0.5 decision and acceptance proposal

Historical predecessor V0.4: `11ddc7889c1096d81be0ec444d6ca39d7e272023`. Q01-A/Q02 previously approved, unchanged. All remaining semantic decisions below are candidates; no engineering evidence or authorization. If prior candidate language is less precise, this section supplies the proposed interpretation.

### Q01-B/C/D
- B: same-Strand entire baseline check, including disjoint writes and empty-Strand initial write; stale candidates conflict and are retained, no auto-merge. Different Strands independent.
- C: identify original replay before new-request baseline checks. For a fresh valid authorized, complete, current-baseline request without net changes, return terminal machine-recognizable NO_CHANGES (illustrative name), no accepted transaction/Revision/Asset Version. Durable result bookkeeping is not accepted history. Stale or unauthorized no-op does not bypass checks.
- D: metadata alone cannot advance a version. No real changes plus nonempty transaction metadata returns distinct terminal non-acceptance, not a claim of recorded metadata; metadata with actual changes accepted atomically. Run logs/non-versioned facts remain application-owned.
- Test T01/T02/T03/T06/T07/T08/H05: identical bytes, edit/revert before commit, changed and reverted in two separate commits, stale no-op, metadata-only, lost response, same-ID replay after newer Revision, empty first-write race.

### Q03 — initial scope
普通规则文件、结构化数据、文本和支持范围内二进制；资产级增量。逻辑删除后历史可精确读取，不自动淘汰历史；专用归档/物理治理、超大文件和分块延期。仅可信完整基准工作区可自动推导删除，部分投影只允许明确选定变化。实现后声明容量、资源和查询限制，并测试超限安全拒绝；不在 G-SRS 冻结数字。

### Q04 — authorized reads
Use H04/H07/A01–A03 and A06 as revised: fixed view conditional on continuing authorization, current-only cannot implicitly retain historical access, no switch or false complete/empty; authorized recovery operator separate from original submitter. Cached results, download retries and continuation recheck rights. HLD chooses bounded output check granularity; acceptance tests verify authorization at each boundary and record unavoidable in-flight bytes.

### Q05 — architecture suitability and reusable infrastructure
负责人方向：当前只判断独立 Dot 架构是否合理，不要求先证明经济回报或制定性能/容量指标。长期价值是将版本、历史、原子接受及安全恢复从领域设计中独立出来，使 Agent、Harness、经营本体及应用重构不必重新建设这些机制。评审六概念和三个参考场景是否独立成立、应用是否仅需普通文件与通用调用、是否引入第二权威或重复历史模型、业务规则是否仍在应用层。普通工作区一次更新、变化时至多一次正式接受，无独立 Push；按需读及异常恢复另计。独立契约不要求独立托管平台。A/B/C、LOC/故障分支比例、维护工时、成本周期、性能及规模基准仅为以后可选评估，不是门禁，不要求构建 B；不声称整体成本已降低。

### Q06 — recovery semantics
保留权威原号查询及安全终局、迟到请求禁止重放、重启后接受结果一致、旧备份离线恢复与开放资格分离、权限及引用不回退。无法验证时隔离、明确未知及缺口；不得因保留期或故障造成不安全接受。健康权威应能安全解析受支持的请求。数字 RPO/RTO、备份频率、结果存储策略和服务恢复时间由后续设计及实际需求确定；安全语义不延期。信任边界不承诺任意特权管理员防篡改。

### Q07
Freeze only after independent re-review of revised R1–R6, owner approval of the semantic scope and exact baseline, and recorded consumer conclusion. Verify 40 unique Must/AT, two retired IDs, consumer traceability and negative fixtures. No HLD, M0, implementation or paid experiment authorized by candidate.

## 7. Historical G-SRS targeted second-round review response (2026-12-14)

Review input: SRS V0.6 at `71c9a6cdfc022aebadddfe5842cbddb499cb317f`. The supplied second-round review recognizes the independent architecture, six concepts, single-Strand scope and consumer direction; R1–R5 closed at design level and R6 satisfied under architecture-first scope. F1/F2 are the only new findings in that review. This revision is a design-author response, not a new independent approval.

- F1: H06/W01/W04/T02 explicitly provide pre-acceptance machine-readable candidate diff, fixed baseline, coverage/selection and binding of the exact frozen input. Trusted callers can validate the actual bytes and changes before committing; actual acceptance must match the bound input or reject atomically. Application owns domain approval and freezing; Dot owns generic diff and binding checks. Binding may be a local artifact or equivalent mechanism, not a seventh core object, remote pre-commit transaction, or mandatory extra remote round-trip. CLI names, representation and implementation are HLD decisions.
- F2: T08/A01/A03 distinguish read-only result disclosure from authorized active terminal resolution. An unauthorized attempt is not an authoritative non-acceptance decision for the original request. Existing scoped administrative capability may express resolution authority. No new permission system. Preserve the R1 terminal-race guarantee and R2 recovery boundaries.

Both findings require targeted independent re-review. All 40 Must IDs and architecture-first scope retained. No numerical gate, implementation, merge or HLD authorization.

## 8. Owner approval and freeze (2026-12-14)

The owner explicitly approved the selected final decision: Definition V1.0 and SRS V0.7 as the formal requirements baseline, the current recommended semantic Q decisions, G-SRS, merge of the two reviewed PRs, and entry into Dot HLD. Reviewed content: `edc1f87e217601b49d3f3f3efe6e0fad76fb4937`. This approval supersedes historical pending/gate language in §§1–7 without changing any of the 40 normative requirement rows or AT assertions. R1–R6 and F1/F2 review disposition accepted by owner; no separate independent F1/F2 sign-off or executed test claimed.

Q01-A/B/C/D: single Strand, whole-Strand baseline conflict, valid no-change terminal zero acceptance, metadata-only no version advance. Q02: application owns domain constraints and external effects. Q03: ordinary versioned assets, asset-level increments, complete trusted workspace for inferred deletions, partial selection explicit, logical deletion/history; no fixed numerical envelope. Q04: fixed read scope and continuing authorization; disclosure and state-changing resolution permissions separated. Q05: independent reusable architecture, not quantitative gate. Q06: durable acceptance and safe resolution/recovery semantics, not numerical timing. Q07: this owner decision freezes the reviewed baseline. R1–F2 safety and pre-commit exact frozen candidate diff/binding preserved. No HLD technology decision is pre-approved; no formal implementation, M0, paid experiment or production deployment authorized. Companion product deferred.

## 9. Historical V0.8 scope-change proposal (superseded where changed by §10)

Proposed against approved V0.7 at `e9922c02058adfc086f304a45b44e24c2a65e9f2`. Scope proposal is **not a new approved G-SRS baseline**. HD-07 SSH on-demand execution confirmed by owner. The review requests complete Strand workspaces, asset-level incremental bytes, Strand data authorization, CLI-only history, no application backend/paging/partial projection/asset ACL. PostgreSQL sole candidate architecture in HLD. All original requirement IDs preserved; 39 Must candidates, H07 Deferred (original AT retained), T04/T05 Retired. H01/H04/H06/W01/W02/W04/A01–A03 scoped revisions, W04 additionally durable local pending and update recovery; all other Must rows unchanged. F1 exact reviewed candidate and F2 independent resolve authorization remain. No numerical capacity/ROI targets. Review and approve scope delta before G-HLD closes; consumers must record any deferred backend requirements and cannot claim integration readiness. Prior approval and original assertions remain accessible at the frozen SHA. See [scope-change record](../hld/scope-change.md). No implementation authorization.

Owner scope clarification (2026-12-14): complete managed workspace, automatic additions/modifications/deletions, all effective changes by default, ignore rules, no user-visible staging/add/rm/selective commit. Root .dotignore versioned and untracked-only semantics are design-author recommendations for review, not separately owner-approved details. Exact grammar left to DD. This supplements the V0.8 scope candidate without adding a requirement ID.

## 10. Fourth-round targeted revision (V0.9 candidate)

Review input: HLD V0.2 `e6920d45b8d239d5f35eb8cca8153d9fb4f079bc`. Three inheriting scoped roles Read/Write/Admin replace the five independently configurable capabilities in the V0.8 candidate and historical V0.7 decisions for this proposed scope. Distinct result/resolve operations and effective authorization checks remain, not separate grants. F3-01: trusted full request key and terminal unbound barrier for a never-arrived request; only ACCEPTED requires verified exact original input association, NOT_ACCEPTED verifies irreversible terminal key and any existing binding. F3-02 closed by the supplied review (Write includes historical Read). P2: newly included untracked paths due to changed ignore rules are reported before send; no staging or selection. HD-01–07 accepted; HD-08 targeted revision awaits re-review. H07 remains deferred; 39 Must, 1 Deferred, 2 Retired. §3 and this section override earlier candidate/historical role wording; no new requirement IDs. Owner scope approval and G-HLD still pending, no implementation.

## 11. G-HLD owner approval (2026-12-14)

Owner explicitly stated PR #3 review passed and approved merging it. Approved reviewed SHA: `a6f4b1cfbc2eaf5027b8453dea9c485486a21997`. Definition V1.1 / SRS V0.9 / HLD V0.3 / Roadmap V0.11 and the recorded scope delta form the formal design baseline. §3 and §10 are the approved requirements and interpretation; prior pending language in §§5–10 is historical, superseded by this decision. 39 Must, H07 Deferred, T04/T05 Retired; no requirement row or acceptance assertion changed by approval. All tests unexecuted; consumer deferred obligations remain. No formal implementation, paid experiments, production or consumer storage DD authorized. Naming change will be a separate PR after merge.

## Limited recovery-policy amendment (V0.10 candidate)

R01–R07: BR-H03/T07/T08/W04/I02/I03 and their existing AT cases gain the explicit disaster exception in BR-I03; add negative cross-lineage replay/reference, old pending isolation and new-work acceptance to those oracles. Same 39 Must, no new public concept/CLI, ordinary transaction semantics unchanged. Q06 and historical approval notes apply to normal/continuous recovery; prior fail-closed-for-all-new-work statement is superseded only for approved independent new lineage upon joint approval. V0.9 remains frozen pending approval.


## Joint limited recovery-policy approval (2026-12-14)

Owner confirmed joint re-review passed and authorized freezing Dot PR #9 reviewed technical head `c4f7efa778115d3432c6e5e8a05cbf15bd324f3c` together with the separately recorded consumer-side review. Definition V1.2, SRS V0.10, HLD V0.4 and DD-01 V0.4 / DD-02 V0.5 / DD-03 V0.4 / DD-04 V0.2 approved as a single limited recovery-policy baseline. R01–R07 and P1-01/P2-01 closed at design level. P2-02 long-history measurements carried to DD-05, not executed. Earlier candidate/pending and previous-version status notes are historical; this decision controls current status. Normal acceptance, roles, exact input binding and history commitments unchanged except reviewed limited recovery policy. DD-05 next; G-DD OPEN. No implementation, paid testing, cloud provisioning, production or consumer DD authorization.

2026-12-15 change: [repository-only authorization amendment](../dd/Repository-roles-amendment.md) supersedes earlier role/partial-recovery clauses; other requirement IDs and prior evidence retained.

## E6.0 approved acceptance amendment (2026-12-17)

[Approved E6.0 scope](../engineering/E6.0-closure-scope.md) governs AT-W04, AT-I02, AT-I03 and the software/deployment distinction. BR guarantees and all 39 IDs remain unchanged. R01 ordering proof, R02 actual abnormal PG recovery and R03 real block/inode exhaustion are mandatory software evidence; no physical storage-stack or provider qualification is claimed. No Must promoted by this amendment.
