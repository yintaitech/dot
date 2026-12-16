# Repo-Local-01 — Repository 自包含架构与目录 CLI

> **Current disposition (2026-12-16 12:00 BJT):** implementation independent review, Foundation and [1k/10k calibration](../engineering/Repo-Local-calibration.md) passed; owner accepted 10k performance and cancelled 120k physical/joint 200k metadata acceptance for this milestone. Design-stage gates below are historical. Existing safety/resource bounds remain, no larger-capacity claim, E5/merge/deployment separately gated.

**V0.3 · G-RL 待最终定点复审，仅设计，未授权实现。** 负责人 2026-12-16 09:34（UTC+08）复审基线 [acd9ca6](https://github.com/yintaitech/dot/tree/acd9ca6107b3e1039a7bf1ac4d8ec8a9e3db5cbd)，Request Changes R01–R12。负责人 2026-12-16 09:48 对 [1906e36](https://github.com/yintaitech/dot/tree/1906e36f5e0549d8adf372f124cdde4952ca22ff) 复审确认 V0.2 的 R01–R12 均已落实；仅剩三项局部问题。V0.3 定点修订，其他边界保持 V0.2 不变。PR #21 保持 Draft。原 Repo-Fast-Init-01 不实施，120k/200k、E5、生产均暂停，保留 [原 1k/10k 性能证据](../engineering/Repo-Scale-02-calibration.md)。[配套 Impact](Repo-Local-01-impact.md) 与本篇同审。

## 1. 统一裁决（V0.2 范围保持）

| ID | V0.2 决策（对应复审） |
|---|---|
| R01 | 只在初始化 Clone 全仓；取消全仓 Update、集合观察与恢复、持续同步和自动新增成员检出。完整 Catalog 是有界临时查询。 |
| R02 | 同 Repo 的合法 Strand 名字严格唯一，等于本地一级目录名；数据库唯一约束，无 fallback 映射、无重命名。 |
| R03 | Add 创建远端 Strand+Genesis，按原请求安全恢复；确切永久未接受可释放本地占位，未知保留。最小创建回执，不复制业务 commit system。 |
| R04 | 以当前 Repo + 唯一名称按需 Checkout 已有 Strand；Update 只处理已纳管单 Strand。 |
| R05 | 目录 CLI，根无目标仅 Status 等 Repo 级明确命令；根无目标 Update/Commit 拒绝。无批量 Add/Commit、文件暂存、跨 Strand 写入。 |
| R06 | Clone capture 固定 pins，最后轻量当前 Repo 授权检查，不二次要求全仓最新；READY≠Fresh。 |
| R07 | 可信本地编辑模型，仅必要的路径/身份/事务完整性检查；无全局物理注册、全仓扫描或复杂防复制机制。 |
| R08 | 私有 staging + durable seal + 单次 no-replace rename + fsync，失败可重建；无父目录持久票据、锁与逐成员恢复。 |
| R09 | .dot 内最小 per-Repo SQLite: metadata、workspace binding、单 Strand Add/Checkout intent；必要版本水位归入 workspace state，不维护 Catalog 副本。 |
| R10 | 原 E3/E4 单 Strand 历史、Base/Freeze/Pending/Result/Resolve、独立授权、正常事务/故障回归不变。 |
| R11 | Clone 1k≤20s/10k≤200s，探索10s/100s；校准单操作及并发，不再验收全仓增量 Update。 |
| R12 | 同步修订 Definition/SRS/HLD/DD/工程/CLI；明确旧代码退役清单与测试门禁。 |

**V0.3 定点回应：** V03-R01（P1）§3/§7 更高 HEAD 必须在原 known_head.seq 保留原精确 Revision；V03-R02（P2）§5 全部私有持久化后才做最终授权；V03-R03（P2）§5.3 复用本仓结构锁实现并发确认和原子 durable READY。新增三项验收，不改变架构、范围或容量门禁。

全仓初始化，按需 Checkout，单 Strand Update，单 Strand Commit。Repository 是资产组织、授权与本地状态边界，独立存在、0～N Strands；Directory 是使用入口、Strand 是独立版本及事务单元、Authority 是远端授权/权威历史、Harness 是 Agent 隔离/业务审批。Dot 不是安全沙箱。无 Repo Revision/Genesis/Commit、跨 Strand atomic transaction、新后台服务或业务暂存。39 Must、六个核心概念及原有业务无关保证保留。

## 2. Repository 自包含与路径模型（R07）

```
customers/
  .dot/
    config                  # 格式、instance UUID、远端 Repo/Authority/Principal
    registry.sqlite         # 本仓目录绑定与未完成 Add/Checkout
    registry.sqlite-wal     # SQLite 管理
    registry.sqlite-shm
    workspaces/<workspace UUID>/
      state                 # 原单 Strand versioned/checksummed record
      generations/          # Base 与恢复必须的旧/新状态
      packages/             # Freeze/Pending，按需
      transitions/          # 单 Strand checkout/update/commit journal，按需
    locks/                  # 本仓结构短锁；每 workspace 稳定锁按需
    publish-seal            # 初始化完成证据，不是当前版本索引
    ready                   # 仅首发完成耐久确认后建立
  customer1/
  customer2/
  untracked-folder/         # 未纳管，不自动 Add/Commit
```

Client 配置只含受信 Remote/profile、SSH host key/credentials、Principal 映射、Authority 连续性证明；不含 Workspace Registry、外置 Stage 或强制 WorkspaceParent。config 严格版本、instance_id UUID、repo_id、原 remote/profile/authority binding/principal，数据库 singleton 精确绑定 instance/repo/config digest；不保存凭据。新 Clone 产生独立 instance；本地元数据不授予远端权限。

**物理身份最小化。** 不持久注册 Repository/.dot/slot 的全局 device/inode/mount 元组，也不做每次操作的全仓验证或跨仓身份查询。普通操作打开物理 CWD，定位最近 .dot（任何存在但不合规的 marker 均停止并报错，不向上回退）；以真实 repo/dirfd 解析一级路径，校验 config/DB singleton、选中 workspace 的 scope、state checksum、Base、引用的 artifact 和锁关联。打开当前文件时做 no-follow/beneath、设备/挂载穿越、特殊文件/硬链接及 fd 身份检查；不把动态 mount ID 当持久身份。持久保留**选中 Strand 根**的 device/inode（以及已有单事务意图中必须校验的实际临时/目标文件身份），目的是防止目录被替换却使用旧 Base 推导删除或恢复时覆盖别的目录；不存全仓 inode 索引，不做全库 slot 扫描。初始 Clone 在一次完整确认时检查所有生成成员与封存，不把这个工作扩大到普通客户操作。SQLite/records 名字绑定与完整性失败关闭，不根据空目录或猜测重建。

同一支持文件系统上静止整体 Rename/移动有效（相对路径、instance、Strand root inode 与 pending key 不变）；先停止 Dot 与编辑者，正常重新打开、校验选中状态。跨文件系统搬移、普通 cp（尤其 Pending 副本）不是受支持的独立 Clone；不尝试自动识别所有可能副本、不为此建设复制防御系统。复制出来的元数据不能自动获得新 instance/原请求身份；如需新独立工作区用 Clone。若目录替换/设备身份无法确认，保留本地状态并明确阻断；不能当成空工作区。恶意同 UID 协同篡改所有本地文件不在威胁模型内。

只支持现有 Linux、case-sensitive UTF-8 本地文件系统和可验证的 durable fsync/no-replace rename；不扩大 macOS/Windows、NFS、casefold filesystem 支持。禁止 Init/Clone 嵌套 Repo；仓库根 .dot 不进入任何业务扫描；Strand 根 .dot/.dotignore 继续原规范（.dotignore 文件自身按旧版本规则），不允许实际嵌套 Repository 元数据进入候选。既有协议合法的普通内部路径如 a/.dot（并非嵌套 Dot metadata）不改变 historical path semantics；发现真实或部分嵌套标记拒绝而非静默删除历史资产。Harness 可独立实现只读挂载、隔离 Agent、审批与凭据管控。

## 3. 最小本地 Schema（R01/R09）

复用 modernc SQLite STRICT、foreign keys、WAL/FULL、独立 1GiB main DB page limit（WAL、暂存、内容、inode 另有边界）；DOTL application_id 0x444f544c、user_version=4，拒绝原全局 DOTR v1/v2/v3，未批准迁移；读取不自动 create。UUID16、digest32、严格 UTF-8/SQLite BINARY、序列非负，状态约束明确。

| 持久数据 | 字段/约束 | 必要性 |
|---|---|---|
| repo_meta（1 row） | instance_id, repository_id, config_digest, format_version, init_seal_digest | 数据库与本地实例绑定，检测错库；不含当前远端 Catalog/READY member count。 |
| workspace | workspace_id PK, name TEXT UNIQUE COLLATE BINARY, strand_id UNIQUE, phase ADD_INTENT / CHECKOUT_INTENT / REGISTERED, root_anchor nullable until exists | 名称就是一级相对目录，索引准确查找；ID 稳定绑定。Add 预分配 Strand ID，Checkout 确认已有 ID 后登记。REGISTERED 要求实际安全根及有效 state。占位只在本仓，含未完成意图。 |
| add_intent | workspace_id PK/FK, request_id UNIQUE, original_binding, owner_principal, request_digest, phase PREPARED/SEND_POSSIBLE/TERMINAL, terminal_receipt nullable | 查询原请求、远端成功或永久拒绝后的可靠恢复；存期至本地完成或安全释放，不用第二业务 Pending。 |
| checkout_intent | workspace_id PK/FK, requested_revision（HEAD 或 exact ID）, selected_revision/seq nullable until pin, verified_head_pin, original_binding/owner, owned transition ref | 仅用于单 Strand 未完成登记，exact retry 不替换 pin；已有工作区 checkout/update 直接复用旧 state/journal。完成即删除活动 intent。 |

每个已登记 workspace 的现有 state 增一个 `known_head`（已验证同一连续 Authority lineage 的最高权威 HEAD Sequence + exact Revision ID，**不是**历史读取 pin 或 Base 第二指针）。Base、Freeze、Pending/Dispositions 均保留旧机制。**V03-R01：历史连续性不能仅比较序号或验证远端自洽。** 对已知 (s,A) 和拟采用当前 HEAD (h,B)，要求 h≥s、h=s 必须 B=A、h>s 必须在同一远端已验证的 scope-specific history prefix 中找到 sequence=s 的确切 Revision ID=A；不同、缺失、不能证明一律拒绝。例：本地 (10,A)，远端 HEAD(12,B)，但其 seq10=C，即使 0..12 自身通过校验也返回授权内 INTEGRITY_ERROR/CONTINUITY_MISMATCH；不能采用 HEAD、改 Base/known_head/覆盖业务文件或清除候选，保全原状态等待 Authority 调查。

在现有 scope 短锁 admit 并 pin current HEAD，复用 DD-01 §3.2 同一 REPEATABLE READ READ ONLY snapshot 内的 verified 0..h prefix scan；将客户端 expected known pair 作为读校验条件，直接在已验证 ordered Revision records 上核 exact scoped seq/id，先于任何成功返回的 snapshot/manifest。显式历史 Checkout 还需在同一 checked current head prefix 内验证 requested historical target；Base 可更早而已知 HEAD 不退。既有 snapshotData/reader prefix checker 增狭窄、明确协商的只读 expected known_head/返回 checked pinned HEAD pair（绑定原请求/scope/authority），正常 HEAD、pin、target 和 proof 同一一致读视图，严格 terminal/EOF/授权完成才可用。不能仅查询两次互不绑定的 HEAD、用缓存/hash 替代精确锚点，或协议不支持则跳过检查。不新增历史链、表、服务或全仓状态；原业务 Commit/Result/Resolve descriptor 与 wire 不变。

水位随已验证 read/receipt 的同一 durably published workspace state 推进；显式历史 Base checkout 不降水位。新 Commit exact acceptance 继承原 authority 基线/前缀验证及回执，只有新 accepted revision 的 validated prefix 包含已知锚点才推进水位；原 Result/Resolve 返回更早的 exact accepted receipt 时按旧原键恢复实际接受 Base、保留较高 known_head，不以当前 HEAD 替代接受结果。同序异 ID 或更高结果不含原锚点则本地阻断，保留 Pending/terminal 材料，不改写远端终局。Add Base=原 Genesis，若 HEAD 已推进仍需验证其包含原 Genesis。合法继任需原 DD-04 proof 及上述前缀校验；新 lineage 仅允许显式 controlled-loss 处置，不自动重置。


**删除** catalog_generation/catalog_member、catalog_observation/retirement、known_pin 全仓 table、全仓 freshness/blocked/plan、全仓 coordinator/refresh lock、global claims/physical_binding、slot promotion、跨仓配额。完整 Catalog 仅在 Clone 私有 staging spool（有界、成功后清理）或只读发现查询中获取。seal 持久化首发 catalog count/digest 及按初始绑定构建的 inventory digest（诊断收据，不维护远端目录副本；后续 Added/Checkout 不更新它）；每个初始 workspace 必要的 ID/pin 已在自身 state，没必要重复保存 catalog rows。Status 从本仓 registry/选中 workspace 获取，不联网，不枚举远端未下载成员。

保留 200k 本地成员/意图行及独立 remote Catalog 200k cap；本仓新增短事务检查实际 count/权限及空间，预留自身意图至完成；不跨仓共享配额，也不宣称 200k 物理容量已达标。保留 per-Strand 100k entry/revision, 10k live assets, 256MiB live data 和原 asset cap；repo 元数据限制不是数据总容量。SQL failure/disk full 不得覆盖已有状态。

## 4. Name 与 CLI（R02/R04/R05）

### 4.1 唯一名称

- Strand 名称是一个合法 Dot 一级目录 **精确 UTF-8 字节**，1–255 bytes（不是字符数），不含 slash、backslash、NUL、ASCII C0/DEL、空字符串、.、..、.dot、.dotignore。大小写区分，不 Unicode normalization/casefold，不 percent-decode，不因路径特殊字符自动改名。允许合法 Unicode/空格/以 - 开头的目录（引号/-- 防 CLI 解析误会）。远端与客户端使用同一个 StrandName 验证契约，使用历史 ValidateRelativePath 的单组件规则加 reserved name。Repo label 与 Principal label 仍按各自既有契约，不错误套用本限制。
- PG UTF8 database, `name TEXT COLLATE "C" NOT NULL`，CHECK octet_length 1..255、禁止字符/保留名，与客户端一致（PG 本身拒绝 NUL）；`UNIQUE (repository_id,name)`。现有 PK repo/strand_id 保留。正式迁移在关闭旧 admission、锁定相关关系后先检查所有实际远端 rows：UTF8 exact byte/length/name、按 (repo,name COLLATE C) group 重名。若数据不合规停；只经明确批准重建证明可丢弃 fixture，需保全资产另行处置，**禁止**自动合并、删除或重命名历史。无自动迁移脚本本阶段，数据检查与 constraint migration 仅在授权实现。DB UNIQUE 为全部创建路径最终边界，不能仅依赖 SELECT。所有 CREATE 入口统一验证；不提供独立重命名 API/更新 name capability。
- Clone/Checkout 直接使用 exact 名称创建一级目录，Registry name→Strand ID 一对一。Catalog 看到重名/非法名称或 name→ID 冲突为不合规/INTEGRITY_ERROR，拒绝完整初始化，不跳过、不 UUID fallback；实际本地目录与声明字节不匹配同样拒绝。远端存在同名且本地有未管非空目录，拒绝覆盖/自动附着/改名。两个不同 Repo 同名合法。已纳管路径不自行重命名。

### 4.2 统一命令表

所有目录参数只针对明确的 Repository/单 Strand；从物理 CWD 向上定位最近有效 .dot，显式相对参数相对 CWD 解析，只允许同仓真实一级根（不把文件/内部子目录变成选择性提交），省略时仅在受管 Strand 根或内部推导该 Strand。绝对路径如保留兼容 alias 必须验证同仓真实根，无 symlink、.. 或 path escape；不接受另一个 scope/remote 覆盖已绑定身份。未管子目录默认不猜 Strand；多个 positional、多目标、CLI glob 批量模式在任何远端 mutating call 前拒绝，shell 展开恰一真实目录仍只是一目标，CLI 不扩展 glob。保留命令词作目录名与 -- 分隔符测试。

| 命令 | 语义 |
|---|---|
| dot clone USER@HOST:NAMESPACE/REPO.dot [DIR] | 全仓固定 pins 一次性初始化；目标不存在；空 Catalog 合法。缺 DIR 用合法 Repo label，否则显式路径。 |
| dot init USER@HOST:NAMESPACE/REPO.dot [DIR] | 现有普通目录绑定空远端 Repository，缺 DIR 当前目录；保留业务文件，不创建 Strand。 |
| dot add DIRECTORY | 恰一已有一级目录，原名创建 Strand/Genesis 并纳管；已合法纳管 ALREADY_MANAGED。 |
| dot checkout DIRECTORY [--revision ID] | **同仓唯一 Strand name**；已纳管按原 clean/no-Pending 契约读取 HEAD 或 pinned 历史；未纳管查当前 Repo 的精确远端 name→Strand ID（无 remote create；结构化 name 不把合法冒号当作 locator 分隔符）、目标不存在或已确认安全空目录；非空拒绝。缺 DIRECTORY 仅在已纳管 Strand 内。 |
| dot update [DIRECTORY] | 仅已纳管单 Strand；Repo 根无目标拒绝；未纳管提示 checkout（若新业务目录则 Add）。不隐式创建/下载其他 Strand。 |
| dot status [DIRECTORY] | Repo 根无目标: 本地状态 counts/JSONL per-member（含 untracked/intent/Pending/dirty，状态只基于本机）；显式目标或在 Strand 内默认为单 Strand。无网络、不是远端 freshness。 |
| dot diff / freeze / commit [DIRECTORY] | 确切一个已登记完成的 Strand：全有效变更，Freeze 原 asset/input digest 规则；commit -m MESSAGE [--context TEXT] [--expect DIGEST]；根省略目标即使只一个 member 也拒绝。无变更保留原 NO_CHANGES/no-message 语义。 |
| dot log / show / verify [DIRECTORY] | 一个确切 Strand；既有 history revision/version/asset selectors、limit、output 和 exact detached read 形式保留。 |
| dot result / resolve [DIRECTORY] --pending | 原 commit request/owner/base/authority/input 绑定恢复。Add replay 仅通过 Add，不伪装成 commit result。完整 detached result/resolve 原 flags 仍可在无 Repo 目录环境使用。 |
| dot strand list | 当前 Repo 授权完整远端发现，含合法 zero member；支持现有显式远端 read-only discovery / summary/JSONL 界限，不持久化 catalog 或隐式 Checkout。 |
| admin | 原 host principal/key/repository bootstrap、repo grant/revoke/list；保留本仓 registry verify（维护 alias）非全局 init/verify。普通 strand create 退役，唯 Add 创建。 |

原 remote:repo/strand locator 不是必需日常 Checkout；现有 exact UUID 显式 detached history/read/admin/recovery 仍支持，若保留 Checkout 兼容 selector 必须解析同一当前 Repo、exact name 与同目录，不引入任意命名。普通 Root 不带目标只允许明确 Repo status/strand list 等，Update/Commit 立即 INVALID_INPUT。Init/Clone 为显式 lifecycle command、非 legacy standalone init。首期不支持 add *, --all, 批量 Add/Commit, 全仓 Update、批量增量更新、跨 Strand write、文件级 staging（shell glob 不当作批量 CLI）。保留原有 --format 和严格 argv parser，不把路径或选项值误识别为命令。--workspace 若作为兼容 alias 仅允许已选同仓确切路径，不能与 positional 同时给，不启用旧 registry。

```sh
dot init dot@host:yintaitech/customers.dot
dot add customer1
dot commit customer1 -m "Initial customer data"
dot checkout customer2
dot update customer1
dot commit customer1 -m "Update customer data"
# 同样：cd customer1; dot update; dot commit -m "Update customer data"
```

## 5. 初始化（R06/R08）

### 5.1 Clone

1. 通过已信 Client profile 解析/核验 exact remote Repository scope、Principal、Authority，完整授权 Catalog capture（set-oriented，0..200k；strict count/order/digest/terminal EOF、SSH exit）；合法空 catalog 与 denied/truncated 区分。每个 name/ID/Revision/Sequence 合法唯一。选定固定 snapshot pins；没有 Repository global Revision。数据仅留有界 private staging spool/流水线。
2. 目标必须不存在，在同文件系统父目录 `mkdtemp` 私有 sibling stage 0700（随机 attempt/instance UUID、创建 owner marker）；不注册全局路径。stage 内部 config 指明初始化类型、目标 basename/parent identity 仅用于首次确认，状态 BUILDING；没有正常 .dot/ready。可验证是自己创建的目录后才写入。映射就是原名称，不转换。按既有 bounded Snapshot batch 分批请求 exact pins、验证每 member/END、完整批次 transcript、EOF 与成功 SSH exit 后才可用；不因 HEAD 后续变化换 pin。可并行构造每个 live + independent complete immutable Base、最终 state/registry rows；不逐 member 注册/发布/journal 或移动 slot，不让 Agent 用未发布 stage。
3. 私有 SQLite 批量事务/复用连接、bounded file writers；建设所有真实目录、state/generation/manifest，验证每初始成员名、scope/pin/字节、identity/location、数量/限额及无额外管理对象；写一次 immutable publish-seal（instance, scope, catalog digest/count, exact initial inventory digest, intended final location）。至少独立 bytes/Manifest/length 验证，不能只校验 write count；验证后的 batch 内容才可进入 seal。零 Strand 按同样的完整 catalog/DB/ready seal 流程，零 workspace。
4. **私有持久化**：所有 worker 结束，final SQLite FULL transaction、WAL checkpoint/close 确认，无未确认 writer/帧；check schema/integrity/foreign keys、seal/config/row 与 state 完整。fsync 最终 config/DB/content/manifest/state、目录 bottom-up（共享父目录一次；复用已同步且未变化的文件），fsync stage 和 target parent。完成全部大量 IO 并封存停写；取得 stage 内既有 structure lock exclusive（稳定 inode 在 seal 之前创建并持久化），保持至 READY 原子发布和耐久确认。
5. **最终授权（紧邻发布，V03-R02）**：复用现有 repository authorization lock/requireRepositoryRole/identity + response guard，候选在现有受限 SSH Catalog protocol 增一项小型 `repository_admit_v1`（exact Repo UUID，current authenticated Operator/Admin，current authority activation/principal、bounded exact success terminal + EOF/exit，拒绝不泄露 metadata；无内容、无 catalog 成员、无新长锁或服务）。实际当前 source 中 admitCatalog 在 repository_catalog 响应内已有这类 role check，尚无独立轻量 public op；提取复用原逻辑并测试，**不是已有可直接调用命令**。若经协议能力协商明确不支持轻量 op（非 denial、超时或中断），显式使用现有完整 authorized catalog 作为 fallback（只核 identity/role/完整协议，不持久化比较 freshness）；绝不退回无最终授权。无权限/错误中断不发布。新增 Revision/Strand 不阻碍已经校验的旧固定集合 READY，无需重新 Clone；后续单 Strand Update 或 Checkout。最终授权须在全部私有持久化成功后完成，随后只做必要、短时的 target/identity/no-replace 检查并立即 Rename，不再安排 SQLite checkpoint、全量扫描或大量 fsync；若必须重做大 IO/验证则先完成后重新授权。最终授权与发布非分布式原子，无法回收先前合法下载的数据，后续远端操作必须重新授权。
6. **发布及 durable READY（V03-R03）**：仍持 Repo 内 structure lock exclusive，执行同一父 dirfd `renameat2(RENAME_NOREPLACE)` stage→target，不覆盖、不跨设备 copy fallback；目标 parent fsync 后按 §5.3 原子发布 .dot/ready，确认 marker 与目录 durable，再释放 lock，返回 OK/READY。任何错误均非成功；输出失败不删除已发布 Repo。无远端长锁、父目录票据。

### 5.2 Init

已有真实目录，验证无已有 .dot/祖先受管/嵌套 repo，保留普通业务文件，不自动 Add。远端完整 authorized catalog 必须为空。私有 stage 仅构建 .dot，seal、全部私有 fsync/SQLite 耐久化并取得其既有 structure lock exclusive；最后再次通过原完整空 catalog 确认身份、角色与空集合，立即 `RENAME_NOREPLACE` 到现有 root/.dot，fsync 两端父目录及 root/.dot；检查后发生远端变化属合法并发，无跨系统原子性。持锁至 §5.3 durable ready marker 确认，保留全部文件/inode，不删除既有 root。与 Clone 同一 SQLite/version marker，0 member 合法，已有同 binding 提示已初始化，不重置。

### 5.3 最小恢复，不用父目录票据或锁

仅 private stage 内 owner/config/instance/seal 记录。两个并发 Clone/Init 同 target 各自 private stage，原子 no-replace 确保至多一个发布；失败者只清理由自己 fd/确定 marker/inode 证明的未发布 stage。没有 parent init lock/ticket、external Registry 或逐客户恢复日志。未发布失败可以删除已确切证明归属的 stage，重新下载；未知 stage 或进程死在 marker 创建前不自动扫描/删除，可由运维显式核对后清理。永不删除目标（包括看似未 READY 的目标）。

| 故障边界 | 安全处置 |
|---|---|
| 未封存/封存但未 rename | 私有 stage 不可供普通 Dot 使用（缺 ready marker）；不要求继续下载；确认归属后重新 Clone。 |
| rename 成功但 parent fsync 或 ready 未完成 | 目标存在且完整 seal/config/instance/真实目标 initial inventory 匹配，无已发布经营修改；status 只读显示 INIT_PUBLICATION_UNCERTAIN 与 instance ID；显式对 **同一目标/同一 instance** 重试确认（见下面），补必要 data/parent/marker sync；不能验证则阻断，绝不删除目标或叫作新 clone。 |
| ready 已持久化但 CLI output lost | 目标已合法发布；status 返回真实 instance/READY；clone 普通重试 ALREADY_EXISTS，不能覆盖。已有编辑/冻结/Pending 不以首发 inventory 比较作为正常运行条件。 |
| 未完成 Init/Clone 遇非原目标、inode 置换、实际文件变化、seal 损坏 | 拒绝确认；保留所有数据，显式人工处理。Init 仅看 .dot 及 root 绑定，绝不清理任何业务文件。 |

**V03-R03：复用 Repo 内稳定的 .dot/locks/structure inode 序列化发布和确认。** 构建时创建同步锁，原 publisher 持 exclusive 跨 Rename 直至 READY marker 耐久确认；锁随 .dot 同一次 rename 入目标，禁止重建锁绕过所有者。两个独立 private stage 仍各自锁，由 RENAME_NOREPLACE 决定唯一获胜目标。确认进程 anchored 打开目标 .dot/locks/structure（no-follow/同 inode），获 exclusive 后**重新读取** config/instance/seal/ready，不依据锁外缺 marker 决定全量校验。首个缺 marker 确认者须核原 seal/config/instance、完整 initial inventory/bytes（Init 仅 metadata 并保留业务文件），完成必要补 sync，随后 fresh authority admission 紧邻 marker publication。另一进程必须在锁内重新判断；如果已 READY 同实例，验证 marker/config/instance 和有界 metadata durability barrier 即重复成功，不联网、不首发全量文件校验、不改业务文件/Base/Freeze/Pending。错误 instance/坏 marker 拒绝；首个确认者中途崩溃锁释放，下一进程按实际 marker 判定，缺 marker 恢复、可见 marker 补耐久。绝不删除 target 或恢复私有下载。

READY marker：在 .dot 内独占创建临时文件（instance ID + seal digest + format/checksum），完整写入并 fsync；no-replace rename 到 .dot/ready，fsync .dot 目录（root/target parent 目录项已先 durable），读回验证，仍持 exclusive 后才返回成功。短写/外来或坏 marker 拒绝，不以存在性视作 READY；marker rename 可见但目录 fsync/输出不确定时，后续持锁校验合法 marker 后仅补 marker/.dot 必要 metadata sync，不根据旧首发 bytes 扫描已经使用的 Repo。缺 marker 才需初始 seal 校验和 fresh admission；无法确认阻断。

普通入口：定位后短取同一 structure shared lock（持它时不得等待 workspace lock），锁内重读 config/instance/marker；缺 ready 时仅允许 status 显示 INIT_PUBLICATION_UNCERTAIN/instance、只读诊断/显式 confirm，禁止普通 workspace/远端操作（独立 detached 命令不受此 repo 门禁）。若 marker 可见且尚不能证明前次耐久性，在 shared gate 补一次有界 marker/.dot metadata sync；同步失败拒绝。正常 READY 不做首发全量检查，释放 shared 后按原单 Strand lock/短 SQL 顺序操作，绝不持 Repo 锁等网络/扫描。

最小确认入口保持 `dot clone USER@HOST:NAMESPACE/REPO.dot DIR --confirm-instance UUID` / `dot init ... --confirm-instance UUID`。普通 retry 发现未确认目标给出确切实例和确认提示，不新建/更换 scope。未完成时 intended parent/name 仅供确认，成功后不限制静止移动。首发 seal 是初始化事件证明，不是经营后的当前状态。无新父目录锁、票据、外部注册、全仓恢复机制。

## 6. Add 单目录生命周期（R03）

### 6.1 最小 creation receipt

实际 V0.1 `store.CreateStrand` 每次在 Repo lock 中分配新的 Strand/Genesis，无持久创建键；名称唯一只能防止重名，不能确定是谁的请求。保留客户端提前分配 stable request_id 与 proposed_strand_id、独立 workspace_id；创建请求与业务 commit 的 key/digest/ledger 分离。客户端持久 intent 在第一次可能发送前写入原 authority binding / owner Principal / Repo UUID / exact name / root identity / request UUID / proposed Strand UUID / domain-separated exact request hash（包含原 Authority lineage ID 和原 binding 的规范编码、repo、authenticated owner、request ID、strand ID、UTF8 length+bytes name；当前 Authority activation 单独按既有协议核验，合法接任不改原 digest）；先 durable PREPARED，再 SEND_POSSIBLE fsync/commit，之后才发 accepting request。无可靠未送达证明时未知，不能产生新请求。

**一个最小 Authority immutable table**（不是第七领域对象）：
```
strand_creation_receipt(
  repository_id, owner_principal_id, request_id, request_digest,
  original_authority_binding, proposed_strand_id, name,
  outcome CREATED | REJECTED,
  genesis_revision_id nullable,
  rejected_reason nullable
)
PK(repository_id,owner_principal_id,request_id)
```
CREATED: FK 到确切 Repo/Strand 及 Genesis revision seq0，genesis 非空、无 reject_reason，original genesis commitment verified。REJECTED: genesis 为空、稳定允许的 reject_reason（NAME_CONFLICT、STRAND_ID_CONFLICT 等经授权且永久终局）；proposed ID 保留请求身份但不表示存在 Strand，拒绝行不引用不存在的 Strand。CREATED 的 repo/strand 唯一（DB partial unique index），原 strands/revisions 表约束继续独立；name/digest/UUID 精确编解码，runtime SELECT/INSERT only（no UPDATE/DELETE）。可合并共享既有 SQL helpers，不引入独立 prepare/resolve/cancel 协议、通用创建事务子系统、第二 business request ledger。保留 receipt 不设自动 TTL，否则迟到请求会重新接受。迁移仅加入约束/receipt，不修改已有正式 revision/Genesis；旧已存在 Strand 无 receipt，不补造。备份恢复及合法 Authority succession 必须覆盖真实 receipt/Genesis；新 lineage 不自动重发旧请求。

现有 repo exclusive row lock + fresh auth，`strand_add_v1` 显式 capability/operation；不支持新协议拒绝，禁止降级无幂等 create。服务端同时：
1. 完整解析，采用 SSH authenticated actor、当前 Repo Operator/Admin，校验当前 Authority/activation 与请求 lineage，client 按现有可信 succession proof 验证原 binding；原绑定进入 immutable receipt 和 digest，接任不替换。不信 caller 自报 owner。查同 orig key 的 immutable receipt **先于**名称冲突。精确 hash/name/proposed_id 一致且 receipt/Genesis 完整：原 CREATED 或 REJECTED terminal；不同则 REQUEST_BINDING_MISMATCH(9)，不改变终局。不能从同名推断成功，不能泄露他人 key。已 advance HEAD 仍返回原 Genesis。
2. 新请求合法且无 receipt：在同一 PG transaction 创建 Strand＋Genesis＋CREATED receipt；若合法 name 已存在或 proposed ID 属于不是原请求的 Strand，写入 REJECTED terminal receipt；不创建任何 Strand/Genesis。DB unique 即使并发或其他合法创建路径仍最终生效；如 constraint violation 导致事务 aborted，使用同 repo lock 内 savepoint/错误分类回滚局部插入后写 terminal receipt，或者重新进入同一序列化事务查询 original key 并持久确切 terminal；不将未提交事务失败当已拒绝。只有已确认 durable transaction 与完整授权响应才认定永久拒绝。无其他隐式写入口，所有写入一致 name constraints。
3. 发送原 creation key/digest/outcome/genesis 或拒绝原因，严格有界 frame/END/EOF/exit 及当前身份/授权 guard。发送超时/截断/角色被撤销（包括 create transaction 已提交但响应被拒）一律不伪造 terminal。无权限/不可用/invalid request/protocol failure 本身**不证明**旧请求永久未接受；未授权不允许探测或写 receipt。原键一旦持久 REJECTED，后续任何迟到/并发原键请求相同则返回 REJECTED，永不能创建。若已发送却拿不到 terminal（比如权限撤销），保留 intent，权限恢复后 exact replay；无通用 Add Cancel。

普通“已经存在”由 terminal REJECTED（写入并校验绑定的拒绝 receipt）明确返回 CONFLICT/NAME_CONFLICT，而不是早期 SELECT 无结果后释放的临时冲突。首次本地路径非法/文件不存在/未派发前独立可证的 PREPARED 失败，可在锁下直接释放；SEND_POSSIBLE 即使实际尚未发出，保守按可能已送达恢复。权限/transport/SQL异常不等同 durable rejection。选择终局 receipt 的成本只在目录 Add 一次，正常经营不引入额外业务事务。

### 6.2 本地流程与安全释放

- 校验命令是已有一级目录、合法名称、无嵌套 Repo、不重叠、物理身份安全；本地已有 REGISTERED 合法管理关系直接 ALREADY_MANAGED/0（即使 dirty、Freeze、Pending 或远端撤权），不进行授权、创建、update 或改 state/文件；该成功只证明已纳管。
- 短结构 txn 创建 workspace ADD_INTENT + request binding/anchor（预先占唯一 path/name/UUID）；按稳定 workspace lock 读取 intent，持久 send-possible 后调用远端。结构锁/SQLite 不跨网络。重试读取原 intent/id；同一目录两进程共享唯一 row/lock；另一独立 Clone 同名 Add 受 PG constraint，至多一个 CREATED，另一收到 REJECTED/冲突。
- CREATED receipt durable 在本地保存并确认精确 Genesis 与当前权限/HEAD 水位，创建 empty Base 与 final state/slot（复用原验证）；全程不移动、不覆盖目录业务字节，即使原业务文件后来正常编辑也保留。完成 fsync → 短 SQL REGISTERED 并删活动意图（必要原创建绑定保留在 state）。若 receipt 已获、local failure，重复 Add 根据真实 slot/intent 恢复原 Strand。原目录换 inode/消失时阻断，不附着到新目录。
- REJECTED terminal：核验原 key/digest/authority 与 exact outcome，在本地 durable intent 保存 receipt；在 workspace lock 下只清理经身份证明、未发布的**内部 Add staging**，绝不删除业务目录或其文件；短 SQLite txn 结束 intent 并释放 path/UUID claim。若清理失败保留 terminal receipt 及恢复门禁直到安全完成；不重新发送创建请求。稳定 lock inode 仅在绑定寿命内使用，释放后新操作分配新 UUID；旧等待者取得锁仍必须重新核验 row/原 key 后才可发送，失效直接退出，不复用旧 UUID。仅安全回收无引用的内部锁。崩溃先前/之后都不能让旧键迟到接受。返回 CONFLICT/对应确定失败，用户现在可以执行合法新操作；同名存在提示 Checkout 至安全空/不存在目录（非空业务目录不直接覆盖）。后续 Add 新键仍会检查同名，绝不绑定已有 Strand。No-send proved terminal local failure 同样安全释放，若不确定则**保留**。
- UNKNOWN：原 intent/row/anchor 必须保留；Commit/Update/Checkout 不能绕过。再次 Add 只恢复原请求；AUTHORITATIVE CREATE 成功但本地仍未完成 = LOCAL_RECOVERY_REQUIRED；新 lineage/权威异常按原人工处置，不创建新键替代。

## 7. Checkout / Update / Commit（R04/R10）

**Checkout 单 Strand：** 当前 Repo 已知，目标 name 即唯一远端 name，先复用既有 `resolve_scope` 的 exact authorized scope lookup（内部 UUID，use unique name index；既有 resolve function须支持 exact Repo UUID + name，最小适配；不要求下载完整 Catalog 来找一个客户）。现有绑定直接用 ID，验证远端 name/scope；未纳管目标真实不存在或经安全确认的空目录才可发起，非空拒绝。No remote create；短事务记录选中 ID、原 authority/owner、requested HEAD or revision 与选中 exact pin（不可在重试时替换），按原逐 Strand protected update/checkout materialization+journal 和完整 verified Snapshot 处理。初始目标 scope/identity 出错时不删除其他目录；恢复同一意图、精确 pin。若其后有编辑/未决业务状态不可重建覆盖。既有 workspace checkout 保留 clean/no-Pending/历史选择契约。

**Update 单 Strand：** 仅已纳管 state，取当前 verified head，按 §3 V03-R01 在经过验证的同一 HEAD 历史中核实 exact known_head Sequence+Revision（包括更高 HEAD 含旧 Revision），锚点 mismatch 拒绝并保留旧状态；原 history integrity/manifest/content、实际 clean/no Pending/Freeze 原规则；基于已验证 Base 增量 fetch 和旧 update action journal，durable 旧完整或新完整（或安全 blocked），先 verify & publish actual state 后再清理材料。更新 exact Base 和 known_head，不回写其他客户或全仓状态。未纳管拒绝，提示 Checkout；root 无目标拒绝，无后台 Catalog refresh；远端有新增成员只由显式 strand list/checkout 获取。合法 stale fork 应由原 authority version conflict 处理。显式历史读取可用原 reference, no watermark downgrade。

**Commit / Freeze / result / resolve：** 已纳管且完整的单 Strand，严格继承原全文件有效变更、.dotignore、byte scan、exact candidate/asset/input digest、原 Authority/Principal/RequestKey/Base、Pending before send、真实 terminal receipt before local finalize、重新 fsync/verify 及 live edits preservation；INVALID/UNKNOWN 不冒充 terminal；ordinary Commit 无隐式 Add，无文件选择、无跨 Strand/Repo transaction；位于 Repo root 无明确 target 拒绝。Freeze 仍独立，--expect 只提交原审核包，不改变 metadata/资产 digest。旧 detached exact Result/Resolve 在无本地 Repo/本地损坏也可依据外部 Harness 原审批绑定使用。Authority legal succession 与 controlled-loss 策略原样，禁止猜测请求结果或丢弃 dirty/Pending。

**锁/并发：** 最小 workspace stable advisory lock（串行该 Strand 的 Dot mutation/transition，允许共享观察）＋Repo 结构短锁/SQLite short transactions。初始 path/ID row reservation 持 structure→SQL，释放后取得 workspace lock；持 workspace lock 才能必要时短取 structure→SQL；结构从不等待某 workspace lock。Network、scan、file IO、approval 等均不持全仓/SQLite write lock；不同 Repo 独立锁、同 Repo 不同 Strand 独立推进。无需全仓 coordinator 锁、跨 Repo Slot 检查或持久化物理集合索引。Status 可逐成员有界读（不是原子全仓视图），只报告本地。保留 editor quiescence 前提：flock 只保护 Dot commands，不防任意同时编辑。损坏的单 state/receipt 阻断该客户，Repo config/schema 破坏则拒绝全仓定位。未发布 clone 可重做，read-only Catalog/Status/Diff/Log 失败重查，Init 保留文件、Add precise recovery、Checkout safe complete bootstrap、Update/Commit 原严谨局部事务；不将 Commit 级复杂度扩散给只读或未发布操作。

## 8. 性能及验收（R11/R12）

实际历史 1k 60.50s / 10k 607.81s；1k local apply 48.506s (80.22%)、snapshot fetch 11.019s (18.22%)，其余约0.94s。此前全仓 unchanged/mixed 增量及注册耗时全部保留原始证据，但**不再做全仓更新验收或优化**。

本轮目标：同原隔离 Linux/ext4/PG17/SSH、4CPU/8GiB 同数据内容/请求版本及授权、独立全量实际 bytes/pins Oracle。1k clone≤20s、10k≤200s；探索10s/100s（不是已测结果）。消除逐 workspace registration/slot 移动/中间 journal、按最终布局 batch SQLite（private transaction可选 NORMAL但最终 full/flush），bounded file worker（初始建议4）与同 batch streaming，保留真实 batch EOF/checks/max64；逻辑 target/base 各 512MiB，双缓冲必须共享实际内存/spool/metadata cap，达到 backpressure，不能仅凭网络 bytes 上限放大本地资源。每个最终文件必要 fsync一次、共享父目录一次、整体 no-replace rename、轻量 final auth；不重复完整 Catalog 作为 freshness。未有新实测不加其它优化。测空 Repo Clone/Init、1k/10k Clone、独立 Add/Checkout/Update/Commit、同仓不同 Strand 及不同 Repo 并发实际锁时间，stage times、SQL trx/writer hold、SSH sessions/endpoint bytes、RSS、allocated bytes/inode；全量独立验收，真实失败留存。历史旧 create+Init 可作参考但非同语义假比较；无需全仓增量 perf gate。正式120k/200k、E5 尚未授权。

| Test | 实际验收 oracle（均未执行） |
|---|---|
| T01–02 | 空 authorized Clone/Init READY zero, real terminal; denied/truncated 绝非空；Init existing nonempty 文件字节/inode 不变、nonempty remote 拒绝。 |
| T03–05 | nonempty/empty dir Add 单 Genesis，零业务 commit，Base=Genesis；重复管理关系，包括 dirty/frozen/Pending，返回0，文件、state、远端 history/网络不变。 |
| T06–08 | durable Add before send、server commit/response lost、local fail、mid-fsync、重复执行，exact old receipt; 两进程同 directory/两个独立客户端同名最多一个 CREATE；other key/owner/digest 和 authority succession/revocation。 |
| T09 | 同名/ID conflict definitive REJECTED receipt、local path release，迟到原键永不接受；kill before/after receipt保存/clear。未确认撤权/timeout 保留原意图。 |
| T10 | 名称约束边界：UTF8 byte 255/256、slash/backslash/control/reserved/duplicate、case difference、跨 Repo 同名。DB 直接写同名/非法拒绝；legacy invalid fixture preflight fail（不自动清理）。clone matching exact dir，错误 catalog fail，no fallback. |
| T11–12 | 按名称 Checkout remote existing new member，无 remote create，空/不存在合法，非空/名称异ID冲突拒绝；未纳管 Update/Commit无写入，提示 Add 或 Checkout。 |
| T13–14 | root explicit dir 与 CWD command equivalence，root no-target Update/Commit 拒绝即使一个，批量 Add/Commit、path escape/invalid flags no side effect。 |
| T15–17 | 单 Strand Update/Freeze/Commit exact digest、实际增量/NO_CHANGES，其他 Strand 无变动；same FS static move 保留 Pending/original key，独立 clones instance/locks 独立；普通复制不自动新 instance。 |
| T18–20 | 私有 stage incomplete, SIGKILL before/after seal/rename/fsync/ready，竞争 target/foreign path、disk full、lost stdout，指定 exact confirm; 已发布存在编辑/Pending绝不删除或重建；Init 业务文件全保留。 |
| T21–23 | 坏 config/schema/record/base、nested mark、symlink/alias/root replaced fail closed；HEAD lower or equal different ID rejected，higher HEAD whose original known seq maps to another Revision rejected；historical checkout pinned lower leaves watermark；valid successor accepted, different lineage/expired authorization denied；两个 clones stale commit conflict preserves bytes。 |
| T24 | 两 Repo 无共享本地写锁，同 Repo 不同 Strand 的慢网络/IO 不阻塞独立操作，单目标恢复串行，无 deadlock。 |

补充原完整 E3/E4：actual Linux/ext4 PG/SSH, approval lost ACK、terminal mismatch、冻结后改文件、ignore carry、各 fsync/second crash、wire caps/high-reuse batch、strict EOF、权限/Principal/Authority、原历史 exact query/golden/Python Oracle、stdout failure /dev/full、资源超限。Clone 核验 remote advance/new Strand 在 final auth 前允许发布固定 pins，撤权拒绝；最终轻量 admission proof 必须是实际 fresh auth，fallback 两次 Catalog 不存 freshness。新验证重点不再测试或允许 collection update partially success、global watermark/refresh、重名映射。

**V0.3 定点追加 oracle（均未执行）：**

| Oracle | 验收 |
|---|---|
| V03-T01 (P1) | 本地 known=(10,A)，独立构造内部自洽但 seq10=C 的 HEAD=(12,B)，实际 Update/Checkout 拒绝，旧 state/Base/known_head/文件/候选/Pending 不变；合法增长包含 A 通过；同序异 ID、缺前缀、低 seq/proof 不完整拒绝；显式历史 Checkout/Base 较早仍要 validated current prefix 包含 A。 |
| V03-T02 (P2) | 真实记录所有 worker fsync/checkpoint 完成、final admission 与 Rename 的单调顺序；私有持久化期间撤权，末次 admission 拒绝且 target 不出现；合法远端新增/推进仍允许发布完整旧 pins；不能证明末次授权拒绝。 |
| V03-T03 (P2) | 实际并发两 confirm 与普通 status/commit；SIGKILL 在 root rename 后 marker 前、temp fsync/marker rename/.dot fsync 各 cut，首个缺 marker 确认者才全量验证；其他仅 metadata 确认或阻断；READY 前不得 workspace send；READY 后编辑或 Pending，再确认不扫首发数据、不改 state；错误 instance/marker 和 fsync 失败保留状态。 |

## 9. 机器错误与变更门禁

沿用 DD-02 0 OK/ALREADY_MANAGED/NO_CHANGES；2 INVALID_INPUT/UNSUPPORTED（未纳管、root未指定、非法名称/路径/老格式）；3 DENIED_OR_UNAVAILABLE；4 CONFLICT（Add only after durable REJECTED receipt; history stale conflict 原语义）；5 UNKNOWN（可能已发送且无 terminal）；6 INTEGRITY_ERROR；7 LOCAL_RECOVERY_REQUIRED（已知创建/accept 后本地未完成，或 clone publish uncertain）；8 LIMIT_EXCEEDED/RETRYABLE（不得掩盖 unknown）；9 REQUEST_BINDING_MISMATCH。新增可机读 reason UNMANAGED / ROOT_TARGET_REQUIRED / NAME_CONFLICT / ADD_INCOMPLETE / CLONE_PUBLICATION_UNCERTAIN / CONTINUITY_MISMATCH / INCOMPATIBLE_LOCAL_FORMAT 等，沿用原 envelope schema，stdout failure非零，不反转权威终局。status/strand list 不写远端、完整 read output 失败不可解释成空。新 creation receipt 独立 wire version；snapshot 只读 expected known_head / checked HEAD proof 显式协商；原 business commit/result wire 不变。

| 阶段 | 状态 |
|---|---|
| Repo-Local-01 V0.3 | V0.2 R01–R12 总体复核通过；V03-R01–03 定点修订，G-RL OPEN |
| Repo-Local-02 | 本地 Schema/定位/单事务状态重构、受影响全局路径退役，未授权 |
| Repo-Local-03 | lifecycle/CLI/Add/DB constraints/Checkout/Clone private publish + final auth，未授权 |
| Regression & Calibration | 独立实现评审、实际常规 CI/故障和 1k/10k 性能，未授权 |
| 120k/200k scale/E5/production | PAUSED |

只改文档，未检查真实远端 DB 数据、未执行源码修改、迁移、生产部署、长/规模验收或 PR 合并。实际数据约束预检、最小 receipt 终局验证以及旧实现退役须进入授权后的工作。以 Impact 文档锁定影响范围。所有旧历史成果和性能数据保持原裁决；新实现必须独立评审与验收，不能以先前 Foundation 通过代替。

**地址语法（负责人 2026-12-16 10:12 裁决）：** Clone/Init 仅接受 `USER@HOST:NAMESPACE/REPO.dot`，末尾 `.dot` 为唯一固定后缀，不属于 Repository 名称。USER/HOST 仅选择预置可信 SSH Profile，不接受未经配置的主机或隐式信任；仓库绑定仍保存确切 Authority、Principal、Repository UUID。后续目录命令无需重复地址。弃用公开 PROFILE:REPO 及 UUID/Remote clone/init 参数。

**Namespace（负责人 10:17 裁决）：** Authority 持久化 namespace UUID 与唯一名称；Repository 具有独立 UUID、namespace_id 外键和 UNIQUE(namespace_id,name)。可信主机运维通过 `dot admin namespace create --name yintaitech` 与 `dot admin repository create --name yintaitech/customers --admin UUID` 管理；不新增 namespace 权限、用户组、组织成员或自助管理。地址只能精确解析已授权的 Namespace/Repository；默认本地目录为 customers。既有非空 Authority 迁移明确拒绝、须独立处置，不默认归属。
