# Repo-Local-01 — Repository 自包含架构与目录 CLI 详细设计

**状态：V0.1，G-RL 独立评审候选；仅设计，未授权编码。** 负责人于 2026-12-16 09:06（UTC+08）明确调整方向。基线 PR #21 HEAD `27e49b7a8dbd0547d27a20195283022cf1b15c90`；保留已复审的远端 Catalog、批量 Snapshot（`c8ee32d`）及 [1k/10k 实测](../engineering/Repo-Scale-02-calibration.md)。Repo-Fast-Init-01 停止实施，旧全局 Registry 路线不作为后续实现要求。PR #21 保持 Draft；正式 120k/200k、E5、生产均暂停。本文及配套 [影响与退役清单](Repo-Local-01-impact.md) 是一个候选变更集，G-RL 通过前不宣称取代已经合并的实际代码；G-RL 后只在另行授权的实施阶段替换旧路径。

## 1. 裁决与目标

| ID | 拟冻结契约 |
|---|---|
| RL01/R01 | 每个本地 Repository 自包含 SQLite、工作文件、Base、Freeze、Pending、锁；删除全局 Workspace Registry，Client 仅配置 Remote/信任/凭据。 |
| RL02/R02 | 从实际 CWD 向上定位唯一 Repository；路径相对、实例身份独立、同文件系统静止整体移动、拒绝副本自动成为新实例。可信本地编辑者不是隔离沙箱。 |
| RL03/R03 | Repository 0～N Strand 独立存在；空 Clone/Init 合法；Init 不写远端、不默纳管；Checkout 只读取既有 Strand。 |
| RL04/R04 | 单目录 Add 建立持久绑定和远端 Genesis，原请求可幂等恢复；不暂存、不提交业务变更。 |
| RL05/R05 | 目录是操作入口、Strand 是事务单元；根目录 Commit 必须指定唯一目标；Freeze/Input Digest/Result/Resolve 契约不变。 |
| RL06/R06 | Clone 私有整仓构建、一次无覆盖 Rename、最终 fsync；未发布失败不需要逐客户恢复；Init 只发布 .dot。 |
| RL07/R07 | READY 表示本地完整发布而非远端最新；独立 pin、完整校验、最终授权；已发布目录观察单调且不可替换有状态文件。 |
| RL08/R08 | 消除重复 SQLite 事务/Slot 移动/持久化中间状态，再限定并行流水线；不削弱已发布数据耐久性。 |
| RL09/R09 | 已发布 Repository 保留原 Standalone 事务可靠性、冻包、未确认结果、跨 Authority 合法继任及业务审批绑定；不同客户普通处理不锁全仓。 |
| RL10/R10 | 1k/10k 同环境、同资产对照与全量独立校验；1k ≤20s、10k ≤200s 为候选第一阶段目标，10s/100s 为探索目标。 |
| RL11/R11 | 新 24 项生命周期验收、扩展故障/竞态/安全回归；旧 E3/E4 事实保留，不追认。 |
| RL12/R12 | HLD/SRS/DD/CLI/运维/测试统一修订；仅一种新本地格式，无静默迁移、重置或两套 Registry 长期共存。 |

设计哲学：Dot 是面向 Agent 优化的通用版本管理；文件系统负责目录组织，Repository 负责本地管理，Strand 负责独立历史与单事务，Authority 负责授权与权威历史，Harness 负责隔离和业务审批。没有 Repository Revision、Genesis、Commit、跨 Strand 原子事务、远端 shell、后台同步服务或文件暂存区。原六核心对象、39 Must 的业务无关能力维持；本次修改其本地接口和实现条件，旧验收不可直接作为新实现通过证据。

## 2. 本地布局与身份

```
customers/
  .dot/
    config                 # 严格格式、版本、实例与远端绑定；不含密钥
    registry.sqlite        # 唯一目录绑定及 catalog 水位，纯元数据
    registry.sqlite-wal    # SQLite 自行管理；可能不存在
    registry.sqlite-shm
    workspaces/
      <workspace UUID>/
        state              # 原 versioned/checksummed workspace record 的新相对布局
        generations/       # 完整已验证 Base；必要的旧/目标代及恢复材料
        packages/          # 仅按需：精确 Freeze、Pending/终局相关材料
        transitions/       # 仅按需：checkout/update/commit 恢复材料
    locks/
      structure           # 单 Repo 稳定 inode
      <workspace UUID>    # 按需创建；同一持续绑定锁不换 inode
    staging/              # 已发布仓库的有界事务临时材料，非初始化全局目录
  customer1/
  customer2/
  untracked-folder/       # 允许存在，不自动纳管或提交
```

- `config` 用现有严格 JSON/envelope 工具（独立 magic + format_version=4；不复用旧外置 v3 schema 标识），包含 local_instance_id 随机 UUID、repo_id、remote_label/profile、原 authority binding（lineage/activation/host-key 既有编码）、principal_id、root_anchor、初始化类型及协议版本；SQLite singleton 绑定 config 的精确摘要/instance/repo。远端名称是显示标签，绝非身份。新独立 Clone 即便同 Repo/目录名也须新 instance、workspace UUID 和独立物理锁。
- Root anchor 在创建时记录完整物理根和 .dot 目录的 device/inode；每个登记目录及 slot 记录各自身份。打开时按物理目录描述符严格检查，拒绝 symlink、路径置换、硬链接替换受管文件、跨 mount/bind alias、特殊对象、异常重复身份。不持久化绝对路径作查找键；持久身份只用于本地普通损坏、复制/替换检测，不代替远端授权。运行期 mount ID 可检测挂载穿越，不把瞬时 mount ID 当作永久 relocation key；设备/文件系统不可确认时保守拒绝。静止同一文件系统整体目录 Rename 支持：所有相对键、inode、instance、原 request key 不变，不需重新登记或改写冻结摘要。禁止运行中移动、单独移动/重命名管理目录、跨文件系统复制搬迁、普通 cp 作为 Clone；复制会产生新 inode，校验拒绝。迁移工具不在本期。可信用户全盘协同修改元数据不在安全承诺内。
- Client 仍可用现有 root-controlled SSH profiles 与授权 continuity proof，保留 strict host key、Admin/Operator 和 Principal 身份；配置仅选择已注册 profile，不能以本地 config、环境变量、CLI 参数直接注入 HostKey/Principal/原 authority 或重定向 pending。无强制 WorkspaceParent/外置 Registry/全局 Stage；客户端配置加载不需要先开数据库。
- `.dot` 可由可信用户读取，不是业务资产；Repo 根的 .dot 绝不扫描，Strand 根 .dot 继续使用原 ValidatePath 保留字规则。禁止在仓库内 Init/Clone 新 Repo，发现实际嵌套 Repo 标记（包括坏 config/registry）阻断扫描及结构操作，不忽略可能的历史资产。原协议允许普通非 Repository 的嵌套路径如 `a/.dot`，其合法历史不更改；不得把真正的内部元数据当普通文件提交，也不得静默过滤既有历史路径。嵌套标记辨识、保留原 literal 路径测试和拒绝的边界由 G-RL 审查。清楚区分本地可信访问与 Harness 按需只读/隔离，不承诺 Dot 自身阻止同 UID 恶意改全部文件。
- 向上定位用实际 CWD 的 fd 链，从最近标记开始，不跟随 symlink；只要遇到 .dot（包括普通文件、部分、损坏、旧版本）就**停止向上**并严格查验，不回退。所有正常仓库操作要求已验证实例；根目录指定路径时只在同一实例内解析，禁止嵌套、越界及隐式新建。无标记时 NOT_REPOSITORY（本地元数据全部丢失时不凭普通文件猜测曾经受管；无法从完全无痕目录证明旧状态不存在）。不允许在已有仓库子目录初始化，故不承诺检测被人完全抹除的非法嵌套实例。Init 必须用户显式指定空远端，发现已知旧状态或未决记录时拒绝；运维经独立原 key 恢复，不以“未找到 .dot”授权销毁/重建。
- 平台继续 Linux/ext4 受支持范围，确切 UTF-8、字节区分大小写，非支持文件系统/不支持原子无覆盖 Rename 或 SQLite durability 时明确拒绝。不扩大 macOS/Windows 生产支持声明。

## 3. SQLite v4 候选物理 Schema

复用 `modernc.org/sqlite`、STRICT、foreign_keys ON、WAL + FULL、4KiB 页、1GiB 主库上限（独立 WAL/暂存/文件字节/inode 门禁），复用现有 SQLite writer/读取/严格 schema 辨识，不将业务字节写数据库。不复用全局 registry_id/absolute anchor/claim/collection/physical_binding 全局键。下表是实现必须兑现的表、键、索引与关系，不是新领域对象。UUID BLOB16、digest BLOB32、序列 int64 非负，字符串 BINARY 规范编码；保留原序列/长度约束，空值只允许状态规定的列。Schema ID 采用 local-repo 专用 application_id（建议 DOTL=0x444f544c）与 user_version=4；与旧 DOTR v1/v2/v3 明确区分，读取 DB 不创建文件也不执行迁移。

| 表 | 最小列与约束 |
|---|---|
| repo_meta | singleton=1, instance_id, repo_id, config_digest, root_anchor, init_kind, init_seal, published_format；local_state=READY/STRUCTURE_RECOVERY_REQUIRED，initial 完整 seal 绑定首发内容（历史收据，不随普通经营更新）；catalog_generation nullable（只有私有构建过程中为空），blocked_reason nullable；计数可从绑定行/观察派生，不维护跨仓 quota。 |
| workspace | workspace_id PK, relative_dir UNIQUE, strand_id UNIQUE nullable（ADD_INTENT 未取得结果可空；本设计预分配 ID，正常非空）, label, phase ADD_INTENT/CHECKOUT_INTENT/REGISTERED, root_anchor nullable（Checkout 创建前为空）, slot_anchor nullable, creation_receipt nullable；CHECK phase/所需字段组合；REGISTERED 必须拥有确切 scope、root/slot 和可验证 state，Base 只由 workspace state 记录提供，不在 SQL 再维护一个可变 Base 指针。 |
| add_intent | workspace_id PK/FK workspace, request_id UNIQUE, proposed_strand_id UNIQUE, original_authority, owner_principal, request_binding_digest, exact_label, original_root_anchor, receipt nullable, phase PREPARED/RESULT_KNOWN；持久化先于发送。收到结果后 atomically 保存确切 Genesis receipt；完成 REGISTERED 后只保留 workspace 中必要不可变创建绑定（request ID, actor, exact name, strand, genesis），清除活动 intent；原 request 永不作为业务 commit key。 |
| checkout_intent | workspace_id PK/FK workspace, requested_revision（指定 UUID 或明确 HEAD selector）, pin_revision, pin_seq, original authority/actor, root_anchor/owned staging, phase；选择到确切 pin 后不得将 HEAD 重试解释为新 pin；已存在工作区 checkout 用原 state transition，不引入第二套 journal。 |
| catalog_generation | generation_uuid PK, count CHECK 0..200000, digest, repo/authority/actor, seal；最多活动 current 和必要构建/旧代，事务切换。 |
| catalog_member | generation FK, strand_id, label, revision_id, seq, PRIMARY KEY(generation,strand_id)，按 label 非唯一索引；完整 catalog 不代表已本地同步。 |
| known_pin | strand_id PK, seq, revision_id；每个已验证本地接受/确切远端观察所见的最高 pin，防止本地 Commit 后收到低于已知的 catalog；只更新经原协议认证/确认结果的 pin，与已接受 base pointer 不混同。 |

约束：已分配/待恢复 workspace 行也占 200,000 本仓成员上限；完整 Catalog cap 200,000、label 4096 bytes、wire 双向/spool/逻辑 512MiB 等 RSC 已实现门禁维持。不能把 200k catalog/metadata 解释为任意文件组合可物理落盘。Add/Checkout 在发出可能改变结构的请求前短事务预留本仓路径、UUID、容量及本地 journal 空间；远端由 Add 引入但本地未完成仍占位。仓储余量不足拒绝新建，已承诺恢复不得因新增占位抢占；预留由本仓实际 workspace 行表达，无单独 global quota/claim 机制。Catalog 收到超限或部分流不得宣称完整，记录只读诊断；已验证的完整新观察必须持久化再允许 refresh/发布（观察事务失败设本仓阻断，见 §8）。保持独立磁盘/inode/encoded byte/SQLite WAL 预算，限额是 admission，不允许破坏已有事务修复。

`workspace_id`、目录、远端 Strand 三者一对一；相对目录仅一级，不允许嵌套或路径交叉；同一 repo 内发现物理 alias 失败。当 READY 单元的 state 文件缺失/损坏，禁止构造空 Base 或从远端覆盖。单 workspace 出错不必阻塞其他健康 Strand 的普通提交；校验到 repo/config/schema/结构不一致涉及身份时整个 repo fail closed。Registry verify 在当前仓库上下文逐行与真实目录、slot、Base/状态相验（空仓也成功）；不扫描全局目录或要求全局 init。临时态和 orphan 的身份化诊断可读、不可静默重置。无需在 SQLite 重复存储 pending input、全部 Manifest 或业务内容。

## 4. 目录映射与命令解析

- Add 仅一级、存在的真实普通目录，名字通过现有 `history.ValidateRelativePath` 的单组件 UTF-8/byte≤255/无控制字符/backslash 等检查，加拒绝 .dot、.dotignore、保留前缀 `.dot-strand-`（以及内部临时目录命名空间），拒绝嵌套 Repo 标记或有既存绑定的别名。默认 exact directory basename 成为远端 Strand label（大小写与 UTF-8 字节不改写）。不支持移动/renaming 单 Strand、显式 Add 指定另一名称、glob 扩展成多参数、多个目录或单文件。shell 已展开为唯一真实目录时 CLI 只看到一个参数；未展开的 glob 不由 CLI 解释，文档禁止用作批量。路径以 `--` 终止选项支持以 - 开头的合法名称。
- 既有远端允许任意合规 4096 字节 label 并可能重名；不能将它直接拼文件路径。Clone 预计算全量映射：可安全作为一级目录且本 catalog 中字节唯一的 label 用原名；非安全/超255字节、保留组件、同名（每个重复均如此）用 `.dot-strand-<canonical-uuid>`（用户 Add 不得选择该前缀）；使用 exact bound mapping，名称不等于 ID。普通仓库名作为 clone 默认目标也须安全，否则要求显式目录。映射写入 SQLite；后续 update 不因 label 变化/新重名改已有路径，给新增成员按已有绑定+完整 catalog 分配确定映射。与未纳管文件/目录冲突时报告 PATH_CONFLICT，不自动覆盖、采用另一名称偷偷跳过或将它纳管。即使 label 是 UUID 也不与 UUID fallback 前缀冲突。JSONL/list 显示 id、label、path，名字可差异；浏览目录无需知道 UUID。明确不改变远端既有 label/history；Add 在发布事务中拒绝其他 Strand exact 同名（不是根据名称判断重试）。详见 §6。
- 所有显式路径从物理 CWD 解释；允许 `.`、普通相对路径及同仓绝对路径（拒绝 `..`、symlink/cross-mount、跨仓目标）；显式 Strand 参数必须解析到一级绑定根，不能把文件/子目录当做选择性提交。省略参数时从当前受管 Strand 根或子目录推导整个 Strand；在未受管子目录不自动猜测父 Repo 的某个 Strand。仓库根不带目标，只有定义为 Repo 命令的允许。显式目标和已有低层 ID/remote 选择器不能相互矛盾；变更操作不接受另一绑定覆盖。
- Parser 一次确定 command、各选项值和最多一个 positional；不再遍历任意 argv 寻找命令，保留 P1 freeze/status 参数值回归；`--format` 输出错误非零（历史 exit contract），空/重复目标和多位置参数在任何远端写入前拒绝。路径可以是命令词；使用 -- 支持特殊目录名，不把 shell 模式当批量功能。

| 命令 | 首期正式语法及作用域 |
|---|---|
| clone | `dot clone PROFILE:REPO [DIR]`，DIR 默认安全名称；目标不存在，完整 catalog；UUID locator 可用 `--remote P --repository R [DIR]`（不同时给 locator）。 |
| init | `dot init PROFILE:REPO [DIR]`，DIR 默认当前已有目录；确认远端空 Repo，初始化 .dot、不建 Strand，不自动扫描/提交。UUID 对等语法。 |
| add | `dot add DIRECTORY`，仅同仓一级已有目录、恰一目标；不是 index，CREATE + 绑定；无参数或多参数拒绝。 |
| checkout | `dot checkout DIRECTORY [--revision ID]` 对已登记 Strand 取 exact pin/HEAD，保留 clean/no-pending safeguards；`dot checkout PROFILE:REPO/STRAND DIRECTORY [--revision ID]` 或 exact --repository/--strand 从同仓 root 注册已有远端、目标不存在/明确空且无绑定；不创建远端、不导入未纳管非空目录；existing 同 ID 可精确重试。checkout 无目标在 Strand 内沿用绑定；在 Repo 根拒绝。无仓库时先 clone/init（非空远端不允许 init，故先 clone）；不再支持独立外置 workspace。 |
| status | 根无参数：本地仓库摘要及成员各状态（未管理/未完成 Add/Checkout、dirty、pending、READY 与 freshness）；空仓合法；`status DIRECTORY` 单 Strand，默认未指定目标在其下同样。无网络。对未知未纳管目录给出 UNMANAGED/NOT_FOUND，不假伪合法空 Strand。 |
| update | 根无参数：完整 Catalog 与按独立 pin 的增量更新；`update DIRECTORY` 或 Strand 内省略：仅一 Strand；不覆盖 dirty/pending 并报告阻断。 |
| diff | `dot diff [DIRECTORY]` / `--from R1 --to R2` / 原版本 diff，须确切 Strand；路径参数不等于文件选择。根无 Strand 拒绝。 |
| freeze | `dot freeze [DIRECTORY]`，完整候选；返回原 asset_digest/request/authority，非普通 status。 |
| commit | `dot commit [DIRECTORY] -m MESSAGE [--context TEXT] [--expect DIGEST]`；必须登记完整 Strand，保留原 no-change-only no-message 检查；根无目标拒绝即便只有一成员；无隐式 Add、push、跨 Strand 或文件暂存。 |
| log/show/verify | `dot log [DIRECTORY] [--revision ID] [--limit N]`；`dot show [DIRECTORY] --revision ID` 及既有 asset/version/transaction/path/output 精确选择器；`dot verify [DIRECTORY]`，根不推断 Strand。保留 detached exact authorized read selectors 和 host `verify --authority`；机器 schema 及 exact historical output 保持。 |
| result/resolve | `dot result [DIRECTORY] --pending` / `dot resolve [DIRECTORY] --pending` 原 key 恢复；保留 detached `--remote --authority --repository --strand --owner --request`（原 key 与权限校验，不要求 local repo）；不能用 Add key 假装 commit result。 |
| admin/strand list | 保留既有 Authority host principal/key/repo bootstrap 和授权 admin、远端 `strand list` 只读发现。普通 `strand create` 公开命令退役；保留一个 Add 专用受限创建协议，不保留第二普通写入口。 `dot admin registry verify` 改为当前本地 Repo verify（仅维护兼容 alias，不是全局数据库），删除全局 registry init。 |

`--workspace PATH` 不再公开作为默认选择器，兼容期只允许作为同仓明确路径的 alias、不得与 positional 同时出现；没有新 architecture runtime 与旧路径双栈，其他独立部署的旧客户端明确不兼容；读取历史/远端 admin/Detached recovery 必须可不依赖本地目录。既有 SSH/JSON envelope、exit codes 0/2/3/4/5/6/7/8/9 按原定义；新稳定 reason: NOT_REPOSITORY/UNMANAGED/ADD_INCOMPLETE/PATH_CONFLICT/ALREADY_MANAGED/INCOMPATIBLE_LOCAL_FORMAT/CLONE_PUBLICATION_UNCERTAIN/CREATE_REQUEST_BINDING_MISMATCH 等映射既有语义（详见 §10）。迁移前在 G-RL 冻结精确命令表与 oracle，不维持重叠 legacy workflows。

## 5. Repository 初始化流程

### 5.1 Clone (0～N)

1. 在 client trust 中解析远端 exact ID/授权 label（重名拒绝），核对 profile/authority/principal；取得完整授权 Catalog，含空集合合法 envelope/END/EOF/SSH success，不能将拒绝/截断当空。验证全量 count/digest/order、UUID、label、Revision & Sequence、独立上限及映射。不存在远端 Repo 与无权限不泄漏区别。选择每 Strand 独立 pin；不引入跨 Strand 原子时间点。
2. 在目标父目录同文件系统创建唯一命名、mode 0700 私有 sibling stage。使用 target-specific 短生命周期初始化票据和锁（§7），不是注册中心；已有目标、已知旧 registry/未知结果不覆盖。构建 .dot/config、SQLite 及所有 child root，保存 instance 和各 scope/anchor。
3. 按现有 bounded batch 协议请求 exact pins（不能用变化后的 HEAD 替代），完成整批身份、Manifest、content、target/base/logical budgets、transcript END、EOF 和 SSH exit 后才能使用；不把一段 streaming output 当完整。按验证好的 snapshot 直接构建最终 Base + live 两份独立内容（无 writable hardlink）；仅完整受保护的已验证对象可入封存。设置 workspace state READY，原 manifest/bytes 规则保持；不需要为每客户发布意图或单独 fsync/commit 中间状态。
4. 分批（建议≤4096 metadata rows/txn）写本仓私有 SQLite，prepared statements、复用连接；写 catalog/known pins/workspace rows，允许未发布期间使用 SQLite NORMAL 的 WAL 批处理（不允许 OFF/跳过已发布数据确认）。最终完整对账：catalog 0..N 与每 row/slot/live 一一对应、identity/base/sequence、Manifest/内容 digest、没有额外管理对象、边界、完整性；来源验证及写入字节 hash/length，落盘元数据核对；无法保持写入完整性证明时重读实际，真实 acceptance 独立全量字节复核。封存 inventory digest 绑定所有目录名、scope、pin、manifest、state digest、anchors、catalog digest 和 config；这不是 Repository Revision/权威认知。
5. 结束所有文件 worker；要求最终 role/lineage/principal 独立核验。可用同一原授权 Catalog 做最终完整核验（不另建服务）。若新增 Strand/Revision 合法，仅将新完整观察写入 catalog/known_pin 与当前 checked-out rows 分离，READY+STALE（需要更新），不下载或替换已经封存版本，不存在全仓最终“最新”承诺；遇成员收缩、版本回退、相同 seq 不同 Revision、身份/授权失败则不发布。最终授权发生在 Authority 处理该请求边界；之后并发撤权与本地 rename 不构成分布式锁，禁止后续新未授权远端操作，不撤回合法已经下载的文件。
6. 必须成功 FULL 同步最终事务、checkpoint TRUNCATE（确认 busy=0、所有 WAL 内容 checkpoint，连接关闭），在只读查验完成记录/integrity/foreign_key/schema 后确保 durable DB 文件/config/state/manifest、内容和子目录：fsync 每个新最终文件一次（可复用写入阶段同步结果），目录 bottom-up，每个共享目录一次；不把 close、SQLite commit 或全局 syncfs 替代文件+目录屏障。WAL/SHM 如仍存在必须按 SQLite 正确 durable 状态处理，候选基线要求无未 checkpoint 帧/无 writer。fsync stage 根和 target 父。收到任何失败均不进入发布。
7. 同一父 fd 上 `renameat2(RENAME_NOREPLACE)` stage -> final；不允许普通覆盖 rename、跨设备复制、existed fallback。fsync 父，重新打开最终 root 验证 instance/seal/inode/SQLite 容量/READY；成功后输出。空 catalog 省略所有成员步骤但同样完成最终授权、seal、fsync、发布。整个目录原子可见，但没有“远端+本地原子”承诺。

### 5.2 Init (已有目录 + 空 Authority Repo)

仅现有真实目录（可以含任意已有业务文件及普通未管理子目录），无 .dot 或受管理 ancestor/descendant（完整有界检查嵌套实际标记，超限拒绝而非跳过）；远端完整授权 Catalog 必须空；不建默认 Strand，不写远端。构建私有同文件系统 .dot metadata tree（零 workspace），禁止触碰现有 live files；最后一次完整 Catalog 必须仍空（新远端成员出现则停止，提示 clone 或显式整理后续；授权检查后的后续合法变化仅 freshness）。按 §7 确认实例，`renameat2(RENAME_NOREPLACE)` 到目标 .dot，fsync repo 根及 staging 源父（若不同）；重读验证。Init 默认不因目录已存在重复返回成功：已合法绑定同一实例提示 ALREADY_INITIALIZED，不改配置/状态；其他绑定或部分/损坏明确拒绝。常规 status 零 Strand 但有未纳管目录；首次 Add 才改变远端。Init/Clone 使用同一 local format、发布验证与身份语义，而非旧 Genesis-only standalone Init。

## 6. Add/Checkout —— 单目录管理关系

### 6.1 Add 精确幂等请求

现有 `internal/store/catalog.go:CreateStrand` 在 repository exclusive lock 后分配随机 Strand/Genesis，写入两表同事务、但每次调用分配新 ID 且 label 非唯一；`catalog_wire.go` 的普通 strand_create 无 durable request identity。仅重试原 endpoint 或查询同名不满足要求。建议复用现有 UUID 和 authority binding，不用业务 commit request ledger 搭载“创建”或生成业务 Transaction。

**最小变化：** 客户端在事务里分配 workspace UUID、稳定 create_request UUID 及 proposed_strand UUID（独立）；先持久化确切 scope（repo, original lineage/activation, principal）、relative_dir/root_anchor、exact_label、selected ID 与 request_digest（domain-separated, length-prefixed exact UTF8 label + repo/owner/request/proposed_strand v1；原始 binding 与本地记录另行绑定，不改业务 input_digest）。提交 SQLite FULL，稳定 lock/intent/目录身份和必要 fsync 完成才允许 SSH accepting create。新 wire operation `strand_add_v1` 明示版本能力；未知支持拒绝 before send，禁止退回无幂等 strand_create。旧客户端写入口在切换部署时封闭；旧 read/commit/snapshot exact 协议不变。服务器 receipt 单独 schema，见下方，保持 Genesis 与历史 commitment 不变。

| Authority 处理 | 原子规则 |
|---|---|
| 请求解析 | 取 SSH authenticated principal，不信请求自报 owner；精确 repo/activation/lineage 检查、请求 UUID/stride/label/digest 验证、当前 Operator/Admin。原 binding 只在允许原 lineage 的合法继任下可复用；不在不同 lineage 重发未知创建。 |
| 幂等 receipt | 在现有 repository exclusive row lock + fresh role 下，以 (repo_id, owner_principal_id, create_request_id) 查 `strand_creation_receipts`。精确 digest/proposed_strand/name 一致且 receipt 与实际 scope、Genesis seq0/commitment 核验一致：返回原 Genesis pin；即使 HEAD 已进展也返回 Genesis，不把当前内容作为初始 Base。Mismatch => CREATE_REQUEST_BINDING_MISMATCH，无写入；跨 owner 不泄露。 |
| 首次 | 无 receipt，若 proposed Strand ID 已存在（不同创建），或任一同名 Strand 存在（包含历史重复）则拒绝，不推断绑定；否则原 CreateStrand 两表插入 + receipt 一笔 PG authority transaction；原 Genesis 仍 independent seq0 empty，不创建 accepted transaction/result。 |
| 响应 | 提交之后按现有新鲜授权边界返回精确 receipt（scope, key, digest, strand_id, genesis_id, seq=0），严格 frame + EOF + exit；响应失败/未知不代表未创建；后续同 key GET-like replay/创建在同一原子入口，权限拒绝不抹去 receipt；禁止远端自动删除。 |

候选 physical table `strand_creation_receipts(repo_id, owner_principal_id, request_id, strand_id, name, request_digest, genesis_revision_id)`：PK repo+owner+request，UNIQUE repo+strand，精确 FK scope、owner、genesis revision（现有复合约束可扩展验证），约束 Genesis seq=0，INSERT/SELECT only，runtime 不允许 UPDATE/DELETE；存量通过当前 PG schema migration 流程显式加表、旧无 receipt 的 Strand 保留、不得补造创建者；在 repository lock 下 exact label 冲突检查与创建同事务，增加 repo/name B-tree（或测量现有 index 后同等方案），不强制清理历史重名。备份/restore/verified continuous succession 包含 receipt 及实际 Genesis，controlled-loss 不发明 outcome；非同 lineage 禁止重发。创建回执是幂等结构操作的内部记录，不是第七个核心对象/新通用事务系统。可用现有 immutable schema 约束等价实现，但必须保存 authenticated owner + exact request binding + original Genesis，不能只依赖名称或 UUID 碰撞概率。Add request 不可在任一旧端点无绑定地接受。

### 6.2 本地 Add 状态机

```
unmanaged -- durable intent + directory identity --> ADD_INTENT
  --> send/replay exact request --> RESULT_KNOWN (receipt durable)
  --> verify exact authorized Genesis / build empty Base + state
  --> durable root/slot state + short SQLite registration TX --> REGISTERED
```

在已存在目录只读验证、保留所有业务 bytes（不移动、不同步、不写文件），无需文件数为零。建立 root physical identity、检查不嵌套 repo 和普通扫描合法性；如用户后来修改正常业务文件，恢复仍保留；目录被移动/替换/丢失时保留意图并拒绝操作，不根据新目录猜原请求。远端结果得知后 re-check 原 binding/receipt integrity/current authorization，并获取确切 Genesis/manifest 空 snapshot（或等价独立受认证 receipt+verify），即使 current HEAD 新增内容也以 Genesis 为 Base，后续 stale conflict 如常。先完成 slot/files/lock/state 耐久屏障，再在 SQLite 结束注册与 intent 清除，以实际 state 和 receipt 两相校验；任何故障恢复重用原 intent/id/inode，不能创建第二 Strand。已持久 READY 的重复 Add 返回 ALREADY_MANAGED/0，无网络、无需重新确认 remote role，**不得**重新 freeze、改 base、清除 pending、改文件或自动 update。部分 Add：重复 Add 同目录恢复原创建；不同请求/新路径/同名 legacy Strand 不自动绑定。对明确“同名冲突”/无权限等拒绝，保留能证明无写入的终局状态；**未知结果不删除/释放**；只有原 key 权威确认不存在且具备无迟到接受风险时才允许显式安全撤销；本期不提供通用 Add cancel/recreate（保守留待运维）。在后续远端授权恢复可重试原 key。成功但 stdout 丢失时，本地 status/retry Add 可观察原绑定，不错误重开请求。
- 两进程同目录：短结构 txn unique(relative_dir)/UUID 只保留一个意图并释放结构锁；按 intent 的 workspace 锁串行检查原键，第二个完成后返回 ALREADY_MANAGED。两个独立 clone 同名 Add：PG repo exclusive lock + exact label check，最多一个创建；未持本地原 key 的另一方收到冲突，不凭名称附着；refresh 不能借普通 Checkout 解决不确定 Add。
- 远端已有 Strand 但本地未绑定：使用显式 checkout 或整仓 update 对合法未占目标创建本地完整快照，永不通过 Add 同名推认。
- Checkout 单既有远端 Strand：必须属于已关联 Repo、授权、精确 ID（唯一 label 可解析）、exact pin；无远端创建。预先持久化 requested selector 和后续 chosen pin，目标不存在或明确空无冲突时建立自包含 root/slot；利用原 checkout WAL/action journal 和 exact physical recovery，不采用 Clone 可丢弃语义。已有绑定只可在同 scope 和正确 authority lineage 中按旧 clean/no-pending 规则 checkout HEAD 或历史 pin；旧 version 不假装远端回退，known_pin 水位不降低。重试不同 revision/target 拒绝。存在非空未管理目录拒绝，不自动 import/merge（Add 是对新客户的管理入口）。

## 7. 私有初始化发布、清理与故障边界

每次 Init/Clone 的目标父目录只创建确定 target-hash 锁/票据 namespace（经严格文件类型与 owner、parent fd identity、mode 检验；非全局状态）；锁只协调同一目标初始化。票据包含 operation kind、target basename/root anchor、repo/profile/original authority/principal、attempt + instance UUID、stage basename/anchor、phase BUILDING/PREPARED/PUBLISHED、seal checksum。初次原子创建且 fsync ticket 与 parent，不能覆盖未知票据；stage 随机模式 0700，先持久化 ownership 再写业务 bytes。负例：两个进程同目标、目标由第三者创建、恶意 symlink/替换、父目录移动/设备不符，不覆盖，返回错误。任何 cleanup 只在锁下以 fd 验证票据记录的 exact stage inode/owned path，**从不**递归删除 target（包括已发布但输出未完成）。不扫描其它仓库/临时目录，不自动回收无归属目录。

| 中断 | 重试/结果 |
|---|---|
| stage/ticket 刚创建，未封存 | 只清理身份已证明的未发布 stage，重新 Clone/Init 获完整新 Catalog；未经完整验证的 stream 不算观察。不能确认 owned stage 时留存、明确诊断。 |
| 完整封存，未 rename | 可丢弃私有 stage，重新从零初始化；若持久票据已确认完整 catalog 观察，继续同 attempt 时校验单调性，允许用户明确放弃整个未发布尝试后重新初始化新实例；不能借此清除已发布仓库水位。 |
| rename 已执行、parent fsync 未确定 | PREPARED ticket 显式标识预期 inode/instance/seal。查看 final path 与 stage，若 final 精确匹配且通过完整发布验证，补 data/parent durability barrier，确认原实例；否则报 CLONE_PUBLICATION_UNCERTAIN，保护两处数据，不依据单一“目录存在”说成功。若 stage 仍确切未发布且 final 不存在，按未发布流程处置。 |
| fsync 成功、输出/票据清理失败 | 已成功的 Repository 绝不删除；重复请求需显式确认 exact ticket，或若 ticket 已清理，普通 clone 对存在的 target 报 ALREADY_EXISTS，status 报实际 instance 与已发布 seal，用户可确认；不制造另一个 instance 或覆盖。 |
| 已发布后有编辑/Freeze/Pending | 不重做 bootstrap、不删除/reclone。若发现残留 PREPARED 票据但现有业务变更，不能按首发 bytes 清理；通过真实 state/identity/既有 durability barrier 核对，再显式运维处置票据。 |

票据在首发耐久性确认后可删除并 fsync 父，稳定 lock 在所有初始化并发退出后有安全清理策略（不 unlink 正被等待的 lock inode；允许保留小型无状态锁锚，非全局 Registry，清理只通过离线确认无持有者）。普通 Repo 打开时不依赖父路径/票据（利于移动），但任何首发 READY 在首次或重启后进行依赖写入/发送之前，必须在真实 root/slot 校验下 re-sync 必要 .dot/config/DB/state/祖先目录 barrier，防止 rename 后进程死但另一个 CLI 先提交。未发布 stage 不作为合法普通 Repo 路径：config 包含预期最终 basename/anchor、首次 publish seal 状态与 init ticket；stage 内普通发现拒绝，publish proof 建立后可移动且不受历史 basename 限制。设计候选用 **发布后本地 durable ready marker** 区分 stage（在最终 parent fsync 后建立并 fsync .dot 及 root）；marker 缺失仅允许按原票据恢复，普通命令 fail closed。该 marker 只证明初始发布，不给业务数据做第二份权威状态。不能仅把 stage READY SQLite 行当可用仓库。Init 对已存在根只发布 .dot，任何失败不删除/变更原业务目录。

## 8. 正常工作区事务、同步与并发

- 重用 DD-03 完整 Base/manifest、严格 path scan、.dotignore tracked-exception、freeze immutable copy、expected input binding、pending-before-send、result terminal receipt-before-local finalize、update action journal、每阶段 fsync 及重启再次耐久屏障。将路径解析/存放位置替换为当前实例 .dot/相对 root 后，协议、request key、asset_digest/input_digest、版本、历史及审批不变。候选包含相同有效资产变更，目录名/instance_id 只本地路由，不混入原业务 digest 或把相同 scope 重新绑定另一个请求。未纳管/创建未完/损坏拒绝 Commit before send。普通无效 commit 不抢占已审核 freeze；普通 commit 与 --expect 行为清晰，不将 Add 解释为 staging。Pending 不允许清空、盲目重试或丢弃，原 detached Result/Resolve 仍可独立使用。
- 只依赖单 Repo 结构锁 + per-workspace 稳定锁 + 短 SQLite transaction。锁序：发现/分配新绑定只持 structure，再短 SQL，释放；对具体 Strand，持其 workspace lock 后按需短暂 structure→SQL（结构操作**绝不在持 structure/SQL 时等待 workspace lock**）；读者同序、恢复重新验证 generation/row 身份；任何操作最多一个 workspace 锁，不跨两 Strand。概览可分成员读取，不宣称原子全仓工作树快照；同一个 Repo 全仓 update 用单 coordinator lock（它只排斥另一个整仓 refresh，不妨碍普通客户更新/commit），网络等待/大文件/工作树扫描不持 structure/SQL。Add/独立 checkout 结构预留与最终绑定是短事务，远端调用持单 workspace 锁。不同 Repo 不共享任何 SQLite/Workspace/操作锁，仅 Client 只读配置与远端必要授权锁。
- 整仓 update：取得完整授权 Catalog → 全部验证 → 单 SQLite observation transaction 写新 generation、与 prior complete catalog 及 known_pin 比较并 atomically 发布指针（配额/资源不足可拒绝并留下本 Repo blocked observation；不得在已完整观察到新水位后接受更旧集合）。若无法耐久保存完整观察，先设可恢复的本 Repo observation marker（bound attempt/digest/scope，短事务，在远端 capture 前；只在结构 refresh 路径，非全局），阻断下一次 refresh 直到能确认 same-or-newer完整观察；完整源须先 durable spool 后进入事务，可复用 RSC catalog stream seal；未收到完整数据可重新请求，但已完整且源未持久化失去时 fail closed/明确运维处置，不比较旧水位冒充连续。既有 workspace ordinary commit 不需依赖全仓 refresh；遇该成员未决 Add/Checkout 继续保守。旧全局 generation/claim 复杂全局恢复退役，**保留**每仓的最小完整 catalog 水位与恢复屏障。
- 新观察比较所有此前见过的成员（不得 shrink）及独立 seq/Revision；本地 verified commit 根据其合法 result 更新 known_pin：原 receipt durable 后、清除 Pending/终局恢复材料前，在同 workspace 锁内短 SQLite 事务推进水位；若事务失败保留可发现的 terminal/Pending 恢复材料，阻止有竞争的整仓 refresh 发布旧观察（refresh start/publish 同结构锁检验活动 terminal transition，禁止在 state/SQL 暂时分歧下宣告新完整水位）。普通其他客户操作不必等待。该顺序不改变已接受远端结果，但显式 historical checkout 不降低已知最大 seq；同序不同 ID 拒绝。Catalog 与本地 Commit 在并发中可能存在先 capture 后 commit 导致旧 pin：用 capture 时的 known-watermark generation 比较，发布前发现本地新接受则拒绝 stale observation 并重新抓取，而不是指为远端历史损坏或降水位。Add 意图、checkout pin 与新观测冲突只针对确切 ID；同 scope 允许已知新成员，未决 create 不能自动采用。
- 将新 catalog 作为 observation，不意味全仓所有 member READY；按目录/固定 ID 比较 base/pin。干净无变化只观察，传输 0；修改/新增用有界 batch Fetch，保持 exact manifest/base/content 与 END 验证，应用前每 Strand 锁下重新读取实际 base/dirty/pending、original scope、chosen pin。网络抓取可无锁只读 immutable Base handle，使用前 revalidate generation/state/identity，变更丢弃该下载而不是覆盖。已有 dirty、Pending、损坏、路径冲突、未完 Add/Checkout 拒绝该成员或整体调用给 partial/stale，其他可独立安全更新，无跨 Strand 原子承诺。不得把未同步成员报告最新、不删目录以迎合 catalog。新增路径短事务绑定且完整 checkout 后状态 READY；未知目录不自动加入。重试重查 complete catalog、恢复原单成员 journal，不要求重下已完成成员，不引入全局计划预留及跨仓恢复。
- 状态输出：local repository 初始发布 READY 与 member local integrity/ongoing/pending 区分；freshness 仅相对最后 verified catalog，`status` 不联网，不承诺实时 HEAD；root status 可以给 count/JSONL per member、未纳管目录（不递归扫描其内容）、blocked/incomplete/dirty，并明确未查询远端。 `update` 返回实际全部成员结果与非零部分失败；不因新 revision/strand 合法出现使本地首发不成立。保留 summary/json/jsonl bounded/终止封套、stdout failure 非零、输出失败不回滚已接受事务。
- 业务和历史正确性仍由 Authority PostgreSQL enforce。已复制到本地的数据撤权不回收，新的 remote read/write/result 必须新鲜权限。发生本地损坏提取原 request binding 只通过可信记录或外部 Harness 原审批关联，禁止从名称/digest 自造原 key。维护操作不自动释放未确认 Add/Commit 的状态。无历史生产数据不等于允许删除当前测试者有状态仓库。

## 9. 性能设计与校准

保持同原 TEST、4 CPU/8GiB、同数据集（99% one 128-byte file + one accepted revision；每百分位四文件及三 revisions）、相同授权/历史和协议。不同 label→目录映射只改变本地路径编码，不评价内容；固定原 fixture labels/IDs/原文逐 byte/pin oracle。实际 measured base 1k 60.50s、10k 607.81s；1k 48.506s apply (80.22%)、11.019s fetch (18.22%)、其余 0.94s；原 local empty registration 25.94s/251.64s 是另外的 workload，不叠加耗时。Unchanged update 1.37/11.08s，mixed 1% changed+1% new 2.62/22.39s，保留原证据。

优先减少实际工作量：1 个 SQLite 实例、分批元数据、一棵 staging、每最终文件只必要 fsync、每共享父目录一次 fsync、无需 N 个独立注册及 Slot 移动；纯生成 Base/READY layout 使用旧验证函数，不绕过 Manifest/content checks。初期有界 1 个 batch in-flight + 4 worker、batch max64/512MiB logical target & base、64MiB metadata、实际 bytes/spool independent；流水线可对 verified batch 与下一 batch 下载做双缓冲（**总**内存/暂存预算明确，不将每 batch cap 当全局 cap；建议最多两个批次 resident，逻辑 target+base 各合计≤512MiB、受 8GiB runtime 约束，达到即 backpressure），所有 staged files 已独立，stream 不留 10k snapshots 内存。No hidden global ControlMaster/timeout increase。第一次优先达到 20/200 秒，探索 10/100 秒需要同时降低 fetch overhead 或 pipeline overlap，不能宣称仅靠 SQLite 达到。每阶段候选速度门槛为真实端到端（直到耐久 publish + 验证），提前标定且不得删除安全步骤。一旦性能失败记录真实原因，下一轮修改另审。

小型回归及独立 review 后校准 1k/10k，建议各 2 次独立新目录、全部报告，中位数及 worst 不隐藏；统一测 SSH sessions & byte endpoints、fetch / verify/write/FS sync/SQLite transaction count and writer hold/publish、RSS/own allocated bytes/inodes、完整 exact file/base/slot count。普通 Add/Commit/single+whole Update/并发两仓、同仓独立 Strand 不退化：与同环境旧单 Strand 操作、whole unchanged/mixed 的配对测量，候选中位≤120%旧值（若新 Add 无同语义旧命令，则同时记录旧 strand_create+Genesis Init 对照；不臆造原基线）。并发实际写锁请求与持有时间重叠测量，不以普通 command elapsed 重叠代替争用。早先 formal 120k/200k 计划 source/threshold 已失效，禁止运行旧脚本；后续新代码、短测、独立 review、校准量化完成再单独批准正式矩阵。不宣称 100k/120k/200k 承载通过。

## 10. 机器语义和验收

新增 reason 不乱改已有退出码：NOT_REPOSITORY/UNMANAGED/PATH_CONFLICT/invalid target = INVALID_INPUT(2)；ALREADY_MANAGED/ALREADY_INITIALIZED = OK(0)，原 NO_CHANGES 按 DD-02 不变；未获授权=DENIED_OR_UNAVAILABLE(3)，旧本地格式 INCOMPATIBLE_LOCAL_FORMAT=UNSUPPORTED(2)，已存在 state/config/schema/authority receipt 损坏=INTEGRITY_ERROR(6)，结构不完整/本地恢复失败=LOCAL_RECOVERY_REQUIRED(7)；ADD_INCOMPLETE 中可能已远端创建但无验证回执时 UNKNOWN(5)，已知结果但本地未完成=LOCAL_RECOVERY_REQUIRED(7)；CLONE_PUBLICATION_UNCERTAIN=LOCAL_RECOVERY_REQUIRED(7)，不存在远端接受结果声明；CREATE_REQUEST_BINDING_MISMATCH 同 REQUEST_BINDING_MISMATCH(9, UNKNOWN，不制造 terminal)，获权确定同名冲突 CONFLICT(4) 但不是 commit NOT_ACCEPTED；限额 LIMIT_EXCEEDED(8)；输出失败按原 workspace CLI LOCAL_RECOVERY_REQUIRED(7)，host-admin 旧退出规则保持不变，完整 stdout 对关键输出失败返回非零（本地 durable remote outcome 不能因输出错误改写）。机器 envelope 继续 dot-cli/1，新增命令和 field version 明确；不承诺旧命令 init 的兼容解析。原 detached request exact key schema 不变；新 creation receipt 单独 versioned，非 commit outcome。详细 wire 契约按 DD-02 amendment，上述 status/exit/reason 是 G-RL 候选契约，编码 fixture 应逐项锁定。

| 验收 ID | 独立 oracle / 最小场景（均待执行） |
|---|---|
| T01/T02 | empty authorized catalog terminal；Clone/Init READY zero；init existing pre/post all bytes and inode unchanged，不产生 authority genesis；denied/truncated catalog 不当空；非空 Init 拒绝。 |
| T03/T04/T05 | 非空/空 dir Add，server 1 strand+genesis seq0, zero asset revisions，local empty base，既有文件 hash 不变；重复 Add（dirty/frozen/pending/remote revoked）0 remote mutations、原状态不变。 |
| T06/T07/T08/T09 | SIGKILL after durable intent/before send、PG committed before response、receipt durable before local READY、output failure；2 processes same dir and 2 clones same label；exact same key only, 1 receipt+Genesis per operation, foreign-owner/mismatch/old lineage/no grant rejected，legacy duplicate labels refused for Add，no name lookup adoption。 |
| T10/T11/T12 | unmanaged/missing/unfinished Add Commit zero sends；whole eligible bytes including .dotignore、correct SHA and one independent revision；no-change empty Strand with existing semantics。 |
| T13/T14/T15 | CWD vs explicit path equivalent candidate/input binding，root omission even one Strand拒绝，多目标/invalid args before server mutation，command-word directory/--/invalid escaped glob tests。 |
| T16/T17 | actual ext4 same-volume static Rename when clean/dirty/freeze/pending, exact instance/request/digest preserved；two clones different locks/anchors, ordinary cp/cross-device fails; no automatic nested init。 |
| T18/T19/T20 | private init cut before/after seal, before/after rename/parent fsync/marker/cleanup, FS full, lost output, target replaced/foreign, no overwrite; verify exact instance/owned stage; if original accepted and application edits, never delete/reclone; old primary/pending recovery preserved。 |
| T21/T22/T23 | .dot bad/unsupported/partial/missing, nested marker/physical alias, no fallback/reset; freeze→explicit commit digest identical，both clones stale conflict remote rejection and dirty preserved。 |
| T24 | concurrent independent repos no shared DB locks; same repo separate-workspace operations overlap with true lock instrumentation, one directory serial and no deadlock. |

Additional RLA-25..35: duplicate/4096-byte unsafe labels and collision fallback, unmapped directory collision blocked; complete authorized Catalog 0/limit+1 and count/digest mismatch; same-seq substitution, shrink, interrupted observation and re-observe regression; concurrent new Add during whole update; legal authority successor and unauthorized/new lineage rejection at every init/add/checkout/commit cut; permission revoke after authorized snapshot and before final publish; legitimate remote advance during clone READY+STALE; 512MiB high-reuse/target resource and incomplete batch diagnostic; real crash after fsync failure & second recovery; output failure `/dev/full` for Add/Init/clone/status/commit; compare existing file/path/ignore, freeze approval, pending/lost ack, history and SSH/PG integrity suites. Test quoted legitimate nested literal .dot asset vs actual nested repo mark. Use real Linux/ext4, PG17, SSH in isolated existing CI/TEST runtime, independent Python expected state/file/hash and DB query audit; fixture code must assert real terminal/exit and not accept synthetic success. No old review passed result becomes a new test pass.

## 11. Implementation and gates

| Stage | scope / required evidence | current |
|---|---|---|
| Repo-Local-01 | this design + companion actual source inventory and coordinated contract changes | design candidate |
| G-RL | independent design review of RL01–12, Add receipt/protocol, directory mapping, filesystem publication, crash durability, migration, CLI output and concurrency; owner approval | OPEN |
| Repo-Local-02 | local format/locator/relative state/locks, retention of existing core, replace active global registry/host use (one format only); scoped tests | NOT AUTHORIZED |
| Repo-Local-03 | Init/Add/Checkout/directory CLI, server receipt and whole clone/update, publish gates | NOT AUTHORIZED |
| Regression | Foundation actual PG/SSH/ext4 plus T01–24 and RLA negatives, all affected review/approval/pending/authority/previous tests; retain historical evidence | NOT AUTHORIZED |
| Calibration | same 1k/10k environment, paired measurements after review/gate | NOT AUTHORIZED |
| Scale / E5 | 120k actual physical+remote, 200k metadata + boundary, new plan/fingerprints and owner approval | PAUSED |

No production deployment, merge, actual code/SQL edits, long test or capacity run in this design-only turn. Scope changes to HLD/SRS/DD are explicitly review candidates, not silent mutation of older frozen decisions. Independent G-RL may revise proposal; only upon separately authorized implementation will legacy code be removed. DotHub and Phoenix Business Harness remain outside this PR; notify consumers of the future CLI/storage contract after G-RL review, don't change them here.
