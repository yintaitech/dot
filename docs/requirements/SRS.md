# Bead · System Requirements Specification

Version: V0.5 — Decision and acceptance candidate
Status: Requirements candidate, not approved or implemented.
Definition source: [Definition V1.0 review candidate](../../DEFINITION.md) and [Roadmap V0.10 review candidate](../ROADMAP.md) in this PR; previous merged Definition V0.11 / Roadmap V0.7 at `4cd9026050721cb822369389ab6ab2e6b9253e39`. Revised together with the SRS, not yet frozen.

## 1. Purpose and boundaries

Bead 是面向 AI 的版本化资产管理系统（TVCS）。本 SRS 将产品定义转化为可验收的通用需求，面向 AI Agent、可信宿主、应用及只读浏览方。六个产品核心概念为 Repository、Strand、Asset、Asset Version、Revision、Transaction。能力不是必须存在的独立对象。不规定数据库、网络协议、物理存储、CLI 命令名、并发算法、数据结构或实现语言。

负责人已确认产品定位：让应用以管理普通文件的方式管理具有完整历史的业务资产，而不必自行设计版本管理、原子提交和历史恢复机制。其余修订仍为候选。

本轮仅形成通用需求候选；消费者专属来源及映射保存在相应私有项目。真实应用完整需求及独立评审尚未闭合。任何工程实施、正式预算、生产数据、部署或 HLD 进入均另行批准。

## 2. Requirements conventions

Must = 首期候选强制要求，尚待 G-SRS 批准；Review = 需 G-SRS 裁决的范围，不可视为已支持；Retired = 已移出范围的历史编号，不作为验收需求，不得复用。需求编号稳定；修改语义须留记录，删除不得复用编号。下表每条均具备来源（Definition 章节）、候选优先级、约束与可验证验收断言。正式证据使用 `AT-<需求ID去掉BR->`；验收断言是 oracle 目标而非已执行测试。具体测试矩阵、环境及数字指标在后续规格中冻结。

### Common semantics

- 正式历史仅由唯一权威接受形成。候选、上传完成、局部持久化和未知结果均不能证明已接受。
- 同一固定 Revision 的读取语义不可因并发变化而漂移；授权撤销可阻断读取，不得以固定版本作为权限豁免。
- 对不存在与无权访问的可观察信息按最小披露原则处理；不得承诺向无权主体区分受保护目标存在性。可诊断结果仅在授权允许时细分。
- 原子接受覆盖同一 Strand 的资产变化及正式结果。Bead 自动检查自身访问权限、基准 Revision 与存储完整性；应用负责业务授权、外部状态、跨 Strand 依赖、共享唯一性/占用以及外部副作用，不由 Bead 执行通用条件。
- 非目标：自动分支合并、离线多主正式写、公开 SDK/API/MCP、通用数据库替代、业务流程、模型训练或学习算法。首期不支持同一事务跨 Strand 原子修改资产（包括跨 Repository 写入）、通用条件表达式、独立控制状态管理、跨 Strand 依赖校验或共享业务约束。治理性删除与冲突粒度的具体规格仍需确认，不静默放宽。

## 3. Normative candidate requirements

### M · 资产与版本模型

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-M01 | Must | §4; §5.1 | **Repository 与 Strand**：提供创建、识别、管理与按授权列举 Repository/Strand 的能力；每个 Strand 具有独立当前 Revision 和唯一正式版本历史；管理范围与版本边界分离。 | AT-M01：在两个 Repository、三个 Strand 中分别创建与更新；仅目标 Strand 推进，授权外范围不可发现。 |
| BR-M02 | Must | §3; §4 | **稳定资产身份**：身份独立于路径、内容与物理位置；修改保留身份；逻辑删除后同路径新建为新身份，原引用不变。首期不自动推断改名或提供专用改名操作；显式删除与新建是不同身份。 | AT-M02：相同内容不同身份；修改与改回各自版本；删除后同路径重建不复用旧身份；未支持改名明确拒绝，普通路径变化不自动识别为改名。 |
| BR-M03 | Must | §4; §5.1 | **独立资产版本**：已接受的 Asset Version 具有精确身份与不可变内容；实际版本化变化生成新版本，未变化资产沿用原版本；版本身份不是内容摘要。 | AT-M03：A/B 初始 V1，修改 A 后 A 为新版本且 B 沿用 V1；读取旧 A 返回原字节。 |
| BR-M04 | Must | §4; §5.1 | **Strand Revision**：每次接受改变 Strand 状态的事务产生对应 Revision；Revision 确定完整逻辑资产集合及对应版本；不强制复制全部内容。 | AT-M04：连续三次事务后逐一重建三个状态，与独立预期一致；拒绝事务不推进。 |
| BR-M05 | Must | §3; §5.1 | **逻辑删除与历史**：支持新增、修改、逻辑删除；删除后当前视图不再把资产作为活跃项，获授权历史读取仍能定位此前版本；治理性物理删除另行定义，不能伪造历史。 | AT-M05：删除后当前列表不含该活跃项，旧 Revision 中仍可读取；普通写权限不能修改过去。 |
| BR-M06 | Must | §3; §5.6 | **统一内容管理**：支持范围内需版本化的结构化数据、文本、一般文件与二进制内容使用同一身份、版本、访问及事务契约；不提供独立不可变或非版本化资产存储；Bead 不解释业务语义；在声明支持范围内保留准确内容。 | AT-M06：单次事务提交 JSON、Markdown、二进制；下载逐字节比较；任何一个不可接受则整组不接受。 |
| BR-M07 | Must | §3; §4; §9 | **最小核心模型**：产品以六个核心概念表达；内容、变化、快照、引用、原子事务、结果与完整性均为能力，不要求使用者管理相应独立对象；不要求业务模型或历史表重构。 | AT-M07：同一 CLI/原语支持三个场景，无新增领域专用核心类型；对照当前状态应用集成。 |

### H · 读取、历史与引用

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-H01 | Must | §5.1; §5.7 | **授权发现与目录**：列举可访问 Repository/Strand、当前 Revision、指定 Revision 的资产及 Asset Version；显式当前查询解析为确定版本；返回足够稳定身份及基本元数据。 | AT-H01：不同主体分别列举，输出严格匹配可见范围；对空授权范围与不存在/拒绝按安全契约处理。 |
| BR-H02 | Must | §5.1; §5.6 | **精确内容获取**：支持按稳定身份读取当前或指定历史版本内容、下载及可用元数据；返回实际版本身份；不可用、损坏、拒绝不得回退到当前或空内容。 | AT-H02：提交新版本后取旧版，逐字节相同；注入缺失、损坏与拒绝得到明确安全结果。 |
| BR-H03 | Must | §4; §5.1 | **精确引用**：可精确引用并解析资产、资产版本、Revision、已接受 Transaction；引用的含义不随新提交改变；不能用引用绕过授权。 | AT-H03：旧引用在更新/删除后解析原目标；错误作用域、未授权与不存在不能泄漏受保护信息。 |
| BR-H04 | Must | §5.1; §5.5 | **固定快照**：选定 Revision 一致视图，可按需读取；完整结果以持续有效授权为前提。仅当前读权不授权读取已成历史的 Revision；不得切换新版、伪造空结果或把部分输出当作完整。 | AT-H04：持续拥有历史读权时分页期间新提交不影响旧视图；仅当前读权在基准变历史时安全终止；缺失内容不得换版。 |
| BR-H05 | Must | §5.1 | **事务与历史查询**：查询已接受事务、Revision、受影响资产版本、实际变化与顺序关系；未接受候选不进入正式历史；应用提供的来源、理由、证据与结果元数据如实保存且可授权检索。 | AT-H05：三次提交加一次拒绝，历史只含三次接受；元数据与对应事务一致，缺失标为缺失。 |
| BR-H06 | Must | §5.1 | **差异**：支持比较指定的授权 Revision 或资产版本，识别新增、修改、删除及未变化；二进制内容级比较不支持时明确报告，不把不支持解释成相同。 | AT-H06：A 更新、B 删除、C 新增、D 不变；对照独立预期；二进制差异及权限负例。 |
| BR-H07 | Must | §5.5; §5.7 | **有界增量查询**：固定版本分页/续读须重验主体、范围和有效权限；授权持续时无重复、缺漏、漂移；失权或续读不合法安全终止，已返回的前缀不得被表示为完整结果。无需全量物化或搜索 DSL。 | AT-H07：100 项分页、并发新版本、历史授权持续/撤销、仅当前读、无效续读及截断区别；完整授权集合对照 oracle。 |

### T · 原子事务、版本检查与并发

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-T01 | Must | §3; §5.2; §5.5 | **唯一权威提交**：本地编辑及候选无正式版本；一次正式 CLI 提交完成所需传输与权威端接受，无独立 Push 必经步骤；成功仅表示权威端已接受。 | AT-T01：离线编辑与上传中断不产生历史；一次成功提交产生正式变化，明确拒绝无版本推进且候选保留。 |
| BR-T02 | Must | §3; §5.2 | **原子接受**：同一 Strand 多资产变更、版本推进、元数据与持久接受结果具备统一原子语义；不能出现内容或结果只部分正式生效。 | AT-T02：分别在内容准备、权限与版本核验、接受边界、响应前注入故障；恢复后权威状态为完整旧态或完整新态。 |
| BR-T03 | Must | §3; §5.2; §5.3; Q02 | **自动基准版本检查**：工作空间保存固定基准 Revision，常规提交无需调用者手动构造版本条件或依赖集合；权威端在接受边界核验 Bead 写权限、版本及完整性。首期采用同 Strand 基准 Revision 一致性检查作为候选方案，过期基准不得静默覆盖。 | AT-T03：常规提交无显式条件参数；有效基准及授权可接受，过期基准、损坏内容及失效 Bead 权限不得产生正式版本；并发核验与接受无失效窗口。 |
| BR-T06 | Must | §5.3 | **独立并发**：不同 Strand 独立推进，不受其他 Strand 的业务内容或版本影响；同一 Strand 的过期基准不得静默覆盖；不自动合并。首期 Strand 级冲突检测为候选方案，待 Q01-B 确认。 | AT-T06：不同 Strand 的有效提交独立成功，即使内容相同也不触发业务唯一性检查；同一基准并发修改不同资产，按候选方案仅先接受者推进，后提交者收到版本冲突并保留候选；核验全部历史。 |
| BR-T07 | Must | §5.2; §5.4 | **事务身份与幂等**：稳定身份绑定作用域、基准、实际内容、范围、元数据及证据等实际输入；相同身份不同输入拒绝，不改原结果。先识别原号重放，再按新请求核验基准及空变化；披露仍检查当前权限。终局在重启/安全恢复后有效，保留期或身份失效不得允许旧号重放。 | AT-T07：原请求成功后当前版本推进，原号仍返回原结果；变更输入各维度拒绝；并发、迟到、重启、保留边界、恢复后重放均最多一次接受。 |
| BR-T08 | Must | §5.4; §5.5 | **结果与不确定性**：原请求查询只读；获当前披露授权时已接受返回原 Transaction、Revision、基准及输入关联。明确未接受须保证旧号此后不能接受；查无记录、超时、失权或过保留期不是终局。权威可用时提供独立于查询的安全解析途径，与迟到接受竞争仅产生原接受或不可接受终局；不能证明则未知并隔离相关写入。独立获权主体可对账，不要求应用扫描历史或自建接受证明。 | AT-T08：查询先到、迟到接受、重启、保留边界、撤权后独立获权主体恢复；原号已接受后再推进版本、丢回执且本地日志失败仍取原结果；终局后旧号不生效。 |
| BR-T09 | Must | §5.2; §7 | **应用责任边界**：Bead 只执行自身访问控制、存储契约、版本检查与原子接受；业务授权、外部状态协调、跨 Strand 依赖、共享业务约束、领域合法性及外部副作用由应用承担。应用可把控制信息作为普通 Asset 管理，Bead 不解释其语义。 | AT-T09：以普通资产保存不同领域的控制信息；Bead 不执行其中的业务规则或跨 Strand 唯一性；应用自行拦截业务非法候选，外部执行不被声称与 Bead 提交原子生效。 |
| BR-T10 | Must | §4; §5.2; Q01-A | **单 Strand 资产写入边界**：首期一个事务只能原子修改一个 Strand 的资产，不支持跨 Strand 或跨 Repository 资产写入。超出边界须明确拒绝，不得拆分为多次提交。跨 Strand 业务依赖与共享业务约束由应用负责（T09）；不限制按授权读取其他 Strand 或保存历史引用。 | AT-T10：同 Strand 多资产提交成功；尝试在一个事务中修改两个 Strand 的资产（同 Repository 及跨 Repository），均明确拒绝，无资产、Revision 或接受结果的部分生效。 |

### W · 工作空间与增量

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-W01 | Must | §3; §5.5 | **普通文件工作方式**：Bead 管理固定基准及实际覆盖范围。仅可信完整基准工作区可自动推导删除；部分投影只允许明确选定的变更（无隐式删除），未物化、被过滤、读取失败或范围外资产不能推导删除；无法验证则整笔拒绝。应用不维护全量清单/Diff。 | AT-W01：完整工作区编辑、删除、新建；部分取 A、B 未下载、C 无读权，明确更新 A 后 B/C 不变或安全拒绝且不泄漏 C；失败扫描无误删；空 Strand 两个首次写竞争仅一笔接受。 |
| BR-W02 | Must | §5.5 | **增量获取与提交**：支持首次必要完整物化和后续按需、增量传输；首期以资产为粒度，优先只传缺少或改变的资产内容，授权范围内复用；不强制文件内增量或分块级去重；增量不得牺牲完整历史和原子性。 | AT-W02：大量未变资产中只更新一项；核对传输量不随未变内容线性重复，重建状态与全量基准相同。 |
| BR-W03 | Must | §5.5; §5.6 | **传输中断与普通文件**：支持范围内的文件可流式传输；内容传输可以分阶段；上传完成不等于接受；中断、资源超限、缺失内容或校验失败不得留下可见半提交；未接受内容按授权隔离。 | AT-W03：文本与普通二进制文件混合提交，分别中断上传及接受；验证历史、候选及授权隔离。 |
| BR-W04 | Must | §5.5 | **候选保护与刷新**：拒绝后保留候选；刷新、部分物化及失败重试不得静默覆盖候选、改变固定基准或覆盖范围；未知先安全解析，不允许不安全新接受；交互留设计。 | AT-W04：拒绝、刷新、部分物化失败后比较候选字节、基准及范围；未知时阻断不安全新接受，终局后可重新准备。 |

### A · 权限与接口

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-A01 | Must | §3; §5.7 | **真实主体与作用域**：访问与接受基于可信身份及有效授权，而不是自报模式；区分普通读、历史读、提交及管理能力；默认拒绝越权。 | AT-A01：至少三种分离角色及两个隔离范围；自报身份、扩大作用域、越权管理均失败。 |
| BR-A02 | Must | §5.7; §5.1 | **读取不泄漏**：发现、列表、元数据、引用、历史、差异、内容下载及结果查询均检查有效授权；不通过存在性、错误、摘要、缓存或续读泄漏未授权信息。 | AT-A02：对相同存在/不存在的未授权目标比较外部可观察结果；跨范围引用和摘要不得绕过权限。 |
| BR-A03 | Must | §5.2; §5.7 | **授权变更与接受顺序**：权威以当前有效授权检查每次读取、续页、下载请求/续传及结果披露，缓存命中无豁免；正在传输的读取在下一个受控输出边界重验，撤权后不再授权新输出，已交付或已不可撤回的在途字节无法收回。输出边界和最大批次由 HLD 固定且验收；写权限在接受边界核验。 | AT-A03：撤权与接受、分页、当前转历史、缓存、下载/续传、原请求披露竞争；持续授权才完整，不安全继续被阻断，已发字节边界记录。 |
| BR-A04 | Must | §2; §5.7 | **CLI 唯一外部接口**：外部集成通过版本化 CLI；机器可读结果、明确退出状态、非交互能力、标准输入/文件/流；诊断与正式结果分开；无外部 SDK/API/MCP 依赖。 | AT-A04：两个不同语言调用方及普通 shell 完成读写和结果查询；未知/拒绝/错误可程序化区分。 |
| BR-A05 | Must | §5.7; §6 | **远端可信边界**：支持受控远端权威访问；调用方无需底层数据库凭据或任意命令执行权限；可信提交和普通读取分离；协议、身份绑定及部署方式留待 HLD。 | AT-A05：读取者及提交者仅凭受支持权限操作；尝试越权写入和任意执行均被拒绝。 |
| BR-A06 | Must | §5.7; §8 | **可诊断与兼容**：授权范围内区分空结果、有效结果、不可访问/不可用、冲突、无效输入、可重试失败、完整性问题及未知结果；兼容版本和限制可发现，不泄漏秘密。 | AT-A06：契约测试覆盖每类结果与版本不兼容；机器结果可解析，诊断不混入数据或受保护信息。 |

### I · 完整性、恢复与生命周期

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-I01 | Must | §5.4; §8 | **完整性验证**：能验证资产内容、接受事务、版本关系与历史一致性，检测内容损坏及历史缺失；验证能力和信任边界必须明确，不预设 Proof 对象，不声称抗任意特权重写。 | AT-I01：对合成数据注入损坏、缺失、错误关联；验证工具报告问题，不静默返回成功。 |
| BR-I02 | Must | §5.4; §8 | **崩溃恢复**：恢复一致资产、历史及结果，保留终局防重放；不可确认则未知并隔离相关写入，直至安全解析；未接受候选不能成为正式历史。 | AT-I02：接受及终局解析各边界注入故障，重启、迟到重放，对照独立 oracle，无重复、部分或终局后非法接受。 |
| BR-I03 | Must | §5.4; §8 | **备份恢复**：一致恢复点覆盖资产、历史、结果、终局保护、权限及验证信息；区分离线恢复与开放服务资格。开放前验证有效授权、结果连续性、引用身份及唯一权威；不能证明则相关访问隔离、历史缺口/结果未知、禁止盲重放。旧引用只返回原字节或明确不可用，不得绑定新内容。 | AT-I03：备份后撤权、接受 X、拒绝 Y、旧引用建立，再离线恢复；核验开放门禁、权限不倒退、X/Y 不重放、旧引用不漂移；缺可信材料不开放；损坏/混合备份拒绝。 |
| BR-I04 | Must | §3; §5.1; §5.4 | **历史治理**：普通使用不能改写或丢弃已接受历史，逻辑删除不影响获权历史读取。首期不要求专用存储归档、治理物理删除、迁移或自动历史淘汰；未支持操作明确拒绝。应用业务归档状态可作为普通资产变化。 | AT-I04：普通写不能改史；逻辑删除后获权读旧字节；未支持治理操作拒绝；业务归档状态只按普通版本管理。专用归档另行批准后验收。 |

### N · 非功能与可验收性

| ID | Priority | Definition source | Requirement and boundary | Acceptance assertion |
|---|---|---|---|---|
| BR-N01 | Must | §5.6; §8 | **支持范围与性能**：公开支持的资产大小、数量、历史深度、并发、资源和操作限制；超限明确失败无部分接受；按预先批准工作负载验证读取、提交、查询及存储增长。 | AT-N01：执行附表 W1–W4 规模测试并记录 p50/p95、传输/存储量、失败率；阈值冻结前不得宣称通过。 |
| BR-N02 | Must | §3; §8 | **最小接入负担**：W5 A 当前态、B 最简等价可靠历史、C Bead，同领域逻辑、任务、部署和 B/C oracle；C 不自建历史表、第二权威、完整清单或正常路径逐文件远端 CLI。计量开发/测试/升级/故障处理和两项维护变更；首个消费者承担全部 Bead 新增成本，复用仅敏感性分析。 | AT-N02：W5 固定任务、两项维护变更，分别记录有效 LOC、独立故障分支、调用、状态、成本、维护改动量；同等安全为硬门槛，阈值见 §6。 |
| BR-N03 | Must | §3; §8 | **领域通用性**：至少三个独立合成场景复用同一核心模型与契约；无领域专属规则或学习算法植入；保留应用提供元数据。 | AT-N03：参考场景 S1–S3 使用同一契约完成正负例；对每个场景的领域规则保留在应用。 |
| BR-N04 | Must | §8; §9 | **可重复工程验收**：正确性与安全先于性能；所有 Must 要求必须有独立预期结果、正负例、实际证据和版本基线；故障注入、权限隔离及恢复测试不可由文档审查替代。 | AT-N04：固定输入、测试版本、环境、日志及 oracle；独立重跑结果；缺失证据不算通过。 |

## 4. Candidate workload and measurable acceptance

这些数字是供评审的合成工作负载起点，不是已验证上限或承诺。G-SRS 必须确认首期容量下限、资源预算、并发、p95 目标、RPO/RTO、保留期与性能/接入阈值；HLD/DD 可细化测试环境，不得事后修改通过条件。

| Workload | Proposed synthetic input | Measure |
|---|---|---|
| W1 correctness | 2 repositories × 3 strands; 20 assets/strand; 10 accepted revisions; text/JSON/binary and deletions | 100% exact state/bytes; 0 partial, unauthorized or duplicate accepted changes |
| W2 mixed ordinary files | candidate 1 KiB, 64 KiB, 1 MiB, 16 MiB synthetic assets; interrupted transfer and mixed commit | exact bytes, resource peak, throughput, failure isolation, candidate retention; sizes illustrative, supported max pending approval |
| W3 history and incremental | 100 strands; selected strand 10,000 current assets and 1,000 revisions; bounded pages of 100; change one asset | p50/p95 reads/commit, page completeness, network and storage growth; no repeated unchanged content transfer beyond protocol overhead |
| W4 concurrent and recovery | 1/4/16 simultaneous clients, independent and same-Strand competing writes, lost replies, restart and backup/restore | outcomes vs oracle, conflict rate, p95, recovery time and recovery point, no illegal acceptance |
| W5 integration | A current state only; B simplest equivalent history; C Bead. Same domain behavior S1–S3; B/C same guarantees and oracle | App LOC, calls, state, failure paths, retrieval, integration/upgrade effort and total cost including Bead development, deployment and maintenance |

W5 待批准阈值候选：C 相比 B 应用侧版本管理/接入有效 LOC、独立存储故障处理分支均减少至少 1/3；统一语言、计数规则，生成文件与测试代码分别报告；无应用自建版本表、无第二接受权威；普通单工作区更新最多一次正式提交。B/C 正确性与安全等价。分别报告 C−A 额外成本、B−C 净收益；预注册使用期、应用数量、人工/基础设施成本和共享成本分摊，验证整体成本下降，不能将预期规模收益当实测。

Detailed proposals appear in §6; approval remains pending, and performance never weakens correctness. Record exact hardware, network, version, input seed, run count and all failed runs. No numeric performance claim until measured.

## 5. Open decisions and G-SRS gate

| ID | Decision required | Required input |
|---|---|---|
| Q01 | Q01-A：首期跨 Strand 资产原子写入暂不支持（已确认）；Q01-B：Strand 级冲突检测为候选，待确认；Q01-C/D：no-op 与纯元数据提交语义待裁决。独立控制状态已移出范围，不再需要单独版本语义 | Consumer scenarios and precise positive/negative oracle; validate compatibility of the confirmed scope at G-SRS |
| Q02 | 已裁决：外部状态、跨 Strand 依赖和共享业务约束由应用负责；首期不提供通用条件事务或独立控制状态。 | G-SRS 核对消费者兼容性及应用保留责任；不得把未满足的业务断言视为已由 Bead 保证 |
| Q03 | Supported versioned asset sizes, retention, maximum transaction and query scope; safe logical deletion/governance. Initial scope: small/ordinary files, asset-level increment; huge-file optimization deferred. Internal size threshold and storage layout remain HLD decisions. | Workload and data lifecycle evidence |
| Q04 | Exact read, pagination/continuation, in-flight revocation and result disclosure semantics | Reference application backend reads and security review |
| Q05 | Throughput, latency, resource, recovery, integration-cost and long-term growth targets | Fixed workloads and intended deployment envelope |
| Q06 | Acceptance proof/trust scope, recovery-point semantics, idempotency retention and unknown-resolution contract | Failure and threat scenarios; no mandatory standalone objects |
| Q07 | Definition baseline version marker and full consumer traceability/dispositions | Owner confirmation, frozen source baselines, independent review |

### Recorded scope decision

Q01-A · 2026-12-14：负责人确认首期暂不支持跨 Strand 资产原子写入。BR-T10 改为明确的首期限制与拒绝验收要求。Q01-B/C/D 尚待确认。

Q02 · 2026-12-14：负责人明确外部状态和跨 Strand 共享约束由应用负责，批准同步精简 Definition 与 SRS。BR-T03 收敛为自动版本及 Bead 权限检查，BR-T04（共享约束）、BR-T05（独立相关状态原子性）退役，BR-T09/T10 明确边界。原 BR-T04/T05 及 AT-T04/T05 不再是首期需求/验收编号，保留历史追溯且不得复用。仅应用资产内容变化由 Bead 版本化；空提交与纯元数据的正式语义仍待 Q01 裁决。若消费者原有断言超出新边界，应由消费者设计解决并单独回归验证，不自动扩大 Bead 范围。

Q03 scope clarification · 2026-12-14: versioned assets only; no dedicated immutable append or mutable asset store. Prioritize many small assets and ordinary files, asset-level incremental transfer, ordinary transfer interruption safety and one authoritative commit after local edits. No initial GB-scale mandate, file-internal delta, chunk deduplication or chunk-resume requirement. Exact capacity and thresholds remain open. A representative consumer uses one fixed workspace and at most one accepted commit per execution; separate append-only evidence and operational state are application responsibilities. This does not prescribe an execution lifecycle for Bead or settle generic no-op/metadata-only semantics.

Joint-review revision: V0.4 addressed R1–R3; V0.5 revises R1–R6 and supplies explicit Q decisions and metrics in §6. All 40 Must and 2 retired IDs retained. Q01-B/C/D and Q03–Q07 await owner approval and independent review.

Initial joint review is with the reference application and independent reviewers; its own backend requires generic read capabilities. The deferred companion product is not a gate dependency.

G-SRS requires fixed source and candidate SHAs, review of all candidate requirements, closure of blocking Q decisions and coverage gaps, independent review, explicit consumer conclusions and owner approval. No HLD advance while open. A consumer implementation is not a gate prerequisite. See [reference scenarios](reference-scenarios.md), [traceability](traceability.md) and [gate status](../reviews/G-SRS.md).

## 6. Decision and acceptance proposal (not approved)

Predecessor V0.4: `11ddc7889c1096d81be0ec444d6ca39d7e272023`. Q01-A/Q02 previously approved, unchanged. All remaining decisions and numbers below are candidates; no engineering evidence or authorization. If prior candidate language is less precise, this section supplies the proposed interpretation.

### Q01-B/C/D
- B: same-Strand entire baseline check, including disjoint writes and empty-Strand initial write; stale candidates conflict and are retained, no auto-merge. Different Strands independent.
- C: identify original replay before new-request baseline checks. For a fresh valid authorized, complete, current-baseline request without net changes, return terminal machine-recognizable NO_CHANGES (illustrative name), no accepted transaction/Revision/Asset Version. Durable result bookkeeping is not accepted history. Stale or unauthorized no-op does not bypass checks.
- D: metadata alone cannot advance a version. No real changes plus nonempty transaction metadata returns distinct terminal non-acceptance, not a claim of recorded metadata; metadata with actual changes accepted atomically. Run logs/non-versioned facts remain application-owned.
- Test T01/T02/T03/T06/T07/T08/H05: identical bytes, edit/revert before commit, changed and reverted in two separate commits, stale no-op, metadata-only, lost response, same-ID replay after newer Revision, empty first-write race.

### Q03 — initial scope
Proposed minimum supported limits, not measured production maxima or simultaneous product of maxima:
| Dimension | Proposed envelope |
|---|---|
| Ordinary regular file | 0 to 16 MiB inclusive; opaque bytes, text, structured files; no symlinks/special-file semantics |
| Transaction | 64 MiB changed content, 256 changed assets, 64 KiB metadata (all bytes before transport encoding) |
| Current assets / history | 10,000 assets in selected Strand, 1,000 accepted Revisions; 100 Strands in test dataset |
| Listing | at least 100 entries/page; 1 MiB serialized page limit; bounded continuation; oversized single item explicit error rather than silent truncation |
| Retention | accepted asset/history and original accepted result associations retained throughout supported repository lifetime; no automatic history purge, special archive or physical deletion initially |
| Partial workspace | only explicit selected changes; automatic deletion inference only trusted complete baseline; ordinary path move not inferred as same asset |

W2 exercises each proposed limit at limit and one unit over with other dimensions held valid; unsupported/oversize request fails without partial acceptance, input may be retained. Above minimum may be supported if declared; no assumption of unlimited data. W3 demonstrates scale and exact old bytes. No application-side full manifest.

### Q04 — authorized reads
Use H04/H07/A01–A03 and A06 as revised: fixed view conditional on continuing authorization, current-only cannot implicitly retain historical access, no switch or false complete/empty; authorized recovery operator separate from original submitter. Cached results, download retries and continuation recheck rights. HLD chooses bounded output check granularity; acceptance tests verify authorization at each boundary and record unavoidable in-flight bytes.

### Q05 — performance and cost candidate
Reference fixture (proposed, not deployment selection): 4 vCPU, 8 GiB RAM, SSD, 100 GiB free; client separate process/host with 4 vCPU, 8 GiB; fixed 20 ms round-trip and 100 Mbit/s link; clean and warm-cache runs separate; measure end-to-end CLI incl process start and transmission. No model calls. W1 exact 100%, zero safety violations. W2 exact boundary bytes, interrupted transfers no partial effects. W3 100 strands, one with 10k assets/1k revisions; initial 10k x 1 KiB, each revision changes one 1 KiB asset; report index/content growth, logical snapshot reconstruction and wire bytes. Proposed p95: listing 100 entries <= 500 ms, exact 1 KiB history read <= 500 ms, one 1 KiB changed-asset commit <= 1 s (healthy valid baseline); 16 MiB file get/commit <= 10 s; initial full W3 materialization <= 60 s. Incremental content payload only changed asset bytes; report metadata/control overhead separately. Authority peak RSS <= 4 GiB in W3/W4 fixture (include all Bead service processes); total resource usage recorded including dependencies. W4 1/4/16 clients, independent and competing same-Strand cohorts separately, independent healthy throughput candidate >= 10 accepted small commits/s at 16 clients, p95 <= 3 s; expected conflicts not infrastructure failures. Repeat each timed cohort >= 100 operations after fixed warmup 20, three independent runs; report all timeouts/failures, no excluding them to pass; report cold runs separately. These are author-selected starting targets, require owner confirmation.
W5 fixed tasks: first write, edit one preserving others, no change, conflict/candidate, historical bytes and diff, authorized continuation, revocation, response lost plus app-log append failure, old-backup recovery. Maintenance: add ordinary asset kind; add optional reason field with old-version compatibility. A/B/C same domain logic, B/C same faults and guarantees, compare at equal deployment or isolate remote cost. Normal full work view update once, changed run at most one accepted commit, no separate Push or per-asset remote CLI loop. Count actual app calls, including reads and exceptional recovery separately. C vs B reduction >= 1/3 for application-side effective version/integration LOC and independent storage fault branches (positive B denominators required; zero baseline reported separately); combined maintenance changes no increase, tests/config/generated/code and glue separately disclosed. First consumer bears 100% incremental Bead design/build/test/deploy/backup/upgrade/operation cost; proposed cost horizon 12 months, same workload and labor rate, measure/estimate labeled separately, sensitivity at 1/3/5 consumers only, no anticipated reuse credited to first consumer. Report total cost and break-even; if not lower only claim demonstrated application/local benefit. No whole-product reduction inferred.

### Q06 — recovery/retention
RPO 0 for accepted state and terminal outcomes under declared process crash/restart fault model; proposed healthy restart RTO <= 60 s. Disaster recovery distinct: proposed backup interval <= 24 h; <= 60 min for offline verification/restore of W3 fixture, not guaranteed safe reopening deadline. Backup age is not permission to lose acknowledged history. Reopen only when authoritative current authorization, all affected outcomes and exact references reconciled and old authority fenced; if proof unavailable remain isolated, show unknown/gap, no unconditional DR RPO/RTO claim. No arbitrary privileged-administrator tamper resistance claimed. Accepted result association retained for repository lifetime; rejection/expired identity protection may be compacted only if old identities can never accept and status disclosure remains truthful; no fixed TTL permitting replay. Under healthy authority and supported request scope, safe resolve reaches a terminal outcome, candidate p95 <= 1 s for small request; partitions or unproven disaster state remain unknown and isolated. Query alone read-only; resolution distinct. Fault sequence W4 includes lost reply + local log failure, delayed arrival, expiry, independent authorized reconciliation, old backup + revocation, stale authority. Safety outranks recovery time.

### Q07
Freeze only after independent re-review of revised R1–R6, owner approval of this packet and exact baseline, and recorded consumer conclusion. Verify 40 unique Must/AT, two retired IDs, consumer traceability and negative fixtures. No HLD, M0, implementation or paid experiment authorized by candidate.
