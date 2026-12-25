# 资产入口优先级设计与当前实现

> 状态：v4 已落地，当前默认评分模型为 `asset-priority-v4`（算法 `bounded_v4`），`asset-priority-v3` 保留为 shadow/replay 对照；画像模型为 `asset-profile-v2`。在线模型配置、影子双算与切换、工具执行层动作日志、全入口置信度与一次性回填、后台原生扫描/自动风险验证/POC 验证动作日志、周期校准建议均已接入。第 10.1 节保留上线前 v2 数据基线，第 10.2 节起记录 v3 设计、v4 迭代及实际落地状态。
>
> 核对日期：2026-12-25。第 1–8 节描述当前代码行为（默认 v4）；第 10 节说明目标、v3/v4 迭代结果和仍受数据条件限制的部分。
>
> 一句话概括：优先级是外网资产上的一个派生字段，取该资产各入口的最高分；它不绑定任务，重算只读取已存证据，不发起扫描或网络探测。Planner 在任务已批准范围内复用同一评分，并叠加覆盖状态、覆盖轮换和决策审计。

## 1. 当前实现结论

### 1.1 已实现

- **入口级评分、资产级展示。** `asset_entry_scores` 按 `(asset_ref_id, entry_kind, entry_key)` 保存最新入口评分，并带 `score_basis`；资产列表的 `assets[].priority` 按有效分取该资产最高入口，并附带原始分、有效分、档位、入口数量、状态、画像完整度和时间。
- **不依赖任务。** 外网资产列表、资产详情、单资产重算和按企业/未归属/全部外网范围批量重算都不要求任务；评分只读数据库中的已有证据。
- **三类入口。** 当前只生成 `asset`、`web_endpoint`、`network_service`。入口类型限制也写在数据库 CHECK 中。
- **双分支、固定分母的可解释评分（v4）。** `risk_backed` 使用 `weakness 60 / exposure 20 / impact 10 / inspection_value 10`，`inspection_only` 使用 `exposure 20 / impact 15 / inspection_value 65` 并按 `inspection_only_cap`（默认 59）缩放。权重是固定的分数份额：每个适用分项贡献 `weight × normalized`，缺失分项记 0 且不重算分母，因此新增证据只会让分数上升或不变；五个分项都使用 0–1 连续值，避免了 v3 把大量入口堆在 59 分的问题。可定位入口都有分，无法定位才是 `unobserved / insufficient_data`。
- **独立质量字段。** `confidence`、`profile_completeness` 与 `priority_score` 分开存储；证据过期可产生 `stale`，但不把旧分数静默清零。
- **全入口置信度。** 所有可定位入口（`asset`、`web_endpoint`、`network_service`）都计算独立的 0–100 `confidence`；无法定位的入口保持 `NULL`。四项因子为证据覆盖、最强来源可靠性、证据族独立性与新鲜度，置信度不进入 `priority_score`。
- **入口证据传导。** HTTP 入口接入风险情报、finding 和精确 URL 扫描候选；服务入口接入 finding、风险情报和精确服务键候选。finding 优先按绑定流量的 URL 归入口，无更窄引用时才从父资产受控继承并标注 `inherited_from=asset`。
- **反馈与审计统一。** 有效分在资产列表、排序筛选、档位计数、公司 Top、详情、解释接口和 Planner 中采用同一口径。人工反馈只调整有效分，不回写原始分。
- **自动重算与模型升级。** 证据触发器写入持久化重算队列；服务内置 singleton worker 认领、重算、完成后删除或失败退避。启动时会把没有当前模型分数行的外网资产排入回填，并把升级前的旧模型快照保存在 `asset_entry_score_shadow`。默认模型从 v3 切到 v4 只执行一次：`asset_priority_schema_flags` 记录 `model_v4_default` 已应用，之后操作员重新激活旧版本或自定义版本不会被重启覆盖；升级时没有自定义 active 版本的安装会同时把 shadow 设为 v3。
- **Planner 主动注入。** 每轮 situational 上下文末尾读取已保存快照，注入 Top 5 候选、依据、缺口、推荐动作、最近动作/冷却、最近决策；因近期策略阻断的入口单独标 `BLOCKED`，不占可执行名次。
- **动作闭环。** `asset_entry_action_log` 保存入口身份、动作类型、检查类别、结果、新证据计数、耗时/成本；`GET/POST /api/asset-priorities/actions` 支持执行包装回报结果。新证据触发重算；`success_no_new_info` 对同入口同类别降温，`blocked` 输出机器可读原因。
- **执行层自动动作日志。** 任务运行中的可执行工具由 `agent/asset_priority_action_log.go` 统一包装：调用前解析资产/URL/服务目标并快照证据水位，调用后比较 HTTP、服务、DNS、证书、画像与 finding 变化，同时解析工具返回的 JSON 计数和证据 ID，自动写入结果分类。工具输入和返回保持不变。
- **后台验证自动动作日志。** 原生扫描结果（`CompleteScanWorkForNode`）、自动只读风险验证（`runRiskVerifyRequest` / `failRiskVerifyRequest` / `reconcileRiskVerificationRequest`）与 POC 验证（`reconcileRiskValidationJob` 及派发失败路径）由服务端直接写入 `asset_entry_action_log`。原生扫描在事务提交后写日志，避免与结果行锁竞争；失败按错误码映射 `blocked / rate_limited / failed`；新证据写入由既有触发器自动入队重算。
- **版本化模型配置与影子双算。** `asset_priority_model_configs` 保存算法、权重、`inspection_only` 上限、档位阈值、时效、冷却与多样性配置；每次评估同时用 active 与 shadow 配置双算并写 `asset_entry_shadow_scores`（任务内评估同样写回）。`GET /api/asset-priorities/models`、`POST .../models`、`POST .../models/activate` 和 `GET .../shadow` 提供查看、创建新版本、切换与差异对比；active 版本不可原地修改。
- **周期校准建议。** `GET /api/asset-priorities/calibration` 基于动作结果、重复无新信息动作、阻断率、反馈分布与当前入口覆盖，返回结构化建议和可提交的 suggested config；worker 每 7 天最多持久化一条评估快照到 `asset_priority_calibration_runs`。校准只给建议，不自动修改 active 模型。
- **列表与界面。** 外网六类资产展示有效分（保留 1 位小数）、档位和 `score_basis`；排序、档位筛选、侧栏计数均采用有效分。资产详情展示 raw/effective、反馈调整、四分项（`normalized`、对总分的 `contribution`、展示用 `rating`，`exposure` 以 0–3 级显示）、画像字段来源状态，以及 `confidence` 数值和可展开的按入口置信度因子（Coverage / Source / Evidence / Freshness）。
- **三域界面约束保持。** 外网、内网、云默认都进入“总览”；优先级评分目前只覆盖外网。内网资产、内网采集源、观测和关系仍强制绑定具体公司，数据库触发器兜底。

### 1.2 已核实的当前边界

- **外网范围。** 优先级评分、队列、API 与界面只覆盖 `asset_refs.plane = 'external'`；内网、云沿用内网公司归属约束，但尚无入口评分。
- **画像时间精度。** 结构化 HTTP 与服务观测有来源级观测时间；`assets` 旧字段没有逐字段观察时间。`score_components.profile_fields` 已记录每个字段的值来源和 `current / stale / missing`，但同一来源内的字段仍共享观测时间。
- **finding 入口归属受现有数据限制。** 有 traffic snapshot 绑定的 finding 可按绑定 URL 精确归属；没有绑定且父资产自身不是该端点时不会向子入口扩散。旧 finding 若没有结构化入口引用，只能留在资产级入口。
- **动作分类基于工具名、命令与结果推断。** 执行包装覆盖常见 HTTP 探测、端口/服务扫描、nuclei/finding 复核、子域/DNS 与导入工具；无法识别的自定义脚本不会被猜测分类，仍可通过 `POST /api/asset-priorities/actions` 显式回报。多目标动作的计数按目标均摊，证据 ID 只在单目标时直接归属。
- **模型切换是全局的。** active/shadow 是数据库全局标记，没有按企业灰度；切换后通过重算队列重新生成全部外网入口的 live 与 shadow 分数。回退方式是激活旧版本，不修改已落库的 `model_version` 含义。周期校准只产出建议，权重与门槛的最终调整仍需操作员创建新版本并确认切换。
- **在线影子与升级基线并存。** `asset_entry_shadow_scores` 保存同一轮评估的 active 与 shadow 双算结果，用于在线对比；旧的 `asset_entry_score_shadow` 继续保留模型升级前的历史快照，二者用途不同。
- **置信度覆盖所有可定位入口，但来源独立性仍是代理。** `asset`、`web_endpoint`、`network_service` 都按证据族覆盖、最强来源、证据族独立性与最新证据时间计算 `confidence`；无法定位的 `unobserved` 入口保持 `NULL`。`source_independence` 目前以不同证据族数量作为保守代理并最高记 4/5，尚未建立完整来源谱系；`confidence` 不参与 `priority_score`。
- **动作日志只记录真实执行。** 工具执行包装与后台 runner 都会写入动作日志，但只有确实发生任务工具调用、原生扫描完成或风险验证/POC 执行时才会产生记录；没有新执行时日志为空是预期行为。业务影响仍是操作员人工标注，未标注时保持缺失并按 0 贡献。
- **背景回填依赖 worker 启动。** 已有库升级后由 `asset-priority-recompute` singleton 首次启动排队回填；未运行服务时仍需手动刷新兜底。
- **同分只来自证据相同。** v4 预演中最大的同分组是 895 个没有任何观测、开放端口、技术栈或高价值命名的裸 IP 资产（13.61 分），其次是 226 个同为 13.69 分的同型资产。模型不使用资产 ID、随机数或来源数量制造差异；要让这些入口拉开差距，需要先补一次端口或 HTTP 观测。
- **业务影响未知时按 0 贡献。** 操作员未标注 `impact` 时该分项适用标记为 false、贡献为 0，但权重仍占固定分母：`risk_backed` 在无影响标注时最高 90 分（仍可达 `critical`），`inspection_only` 最高 50.15 分（仍可达 `normal`）。标注 `1/5` 视为中性基线，`2–5/5` 单调加分，因此任何标注都不会拉低既有评分。
- **v4 的模型参数仍在配置表内。** 权重、上限、档位阈值、时效、冷却和多样性上限可经新版本切换；`inspection_value` 的因子结构（60/15/15/10/10/5 及其规则）属于算法实现，调整它需要发布新模型版本。

## 2. 问题定义与边界

“入口”是可以继续采取验证动作的具体对象：资产本身、某个 HTTP 端点、某个 `host:port/protocol` 网络服务。入口通过 `asset_ref` 关联承载它的外网资产；权限和归属以该引用为准，排序对象仍是入口。

入口优先级回答：**基于目前已知证据，哪个入口更值得先检查？** 任务候选排序另外回答：**在任务当前批准范围、覆盖情况和预算内，下一步看哪个？**

`priority_score` 是检查顺序，不是入侵概率、漏洞确认或授权依据。真正执行动作时仍由现有 scope、策略和审批门禁重新校验。

## 3. 入口对象与输出

### 3.1 三类入口与归一键

| `entry_kind` | 生成条件 | `entry_key` |
| --- | --- | --- |
| `asset` | 每个外网资产都会生成资产级入口 | 固定为 `self` |
| `web_endpoint` | 存在结构化 HTTP 观测时按该观测生成；资产本身是 URL、HTTP 服务或 endpoint 时也会生成资产兜底入口 | 规范化 URL：移除 userinfo、query、fragment、末尾 `/`，空路径补 `/`；无 URL 时退回域名 |
| `network_service` | `asset_services` 中每个服务记录单独生成 | `host:port/protocol`，其中 host 依次取服务 IP、资产 IP、资产域名；协议转小写 |

当前 URL 归一化**不包含 HTTP 方法，也不做高熵路径段脱敏**；只保证 userinfo、query 和 fragment 不进入键。展示标签也可能直接使用归一化后的 URL 或域名。

内网主机/服务和云身份入口在概念上可复用同一框架，但当前库表、评分和界面都没有接入。

### 3.2 输出字段

- `priority_score`：模型原始分 `0–100`，保留两位小数；仅无法定位的 `unobserved` 入口为 `NULL`。`inspection_only` 的实际分布区间是 `0–inspection_only_cap`（默认 `0–59`）。
- `priority_band`：原始档位 `critical / high / normal / low / insufficient_data`；v4 把 `inspection_only` 的加权结果整体缩放到上限 `inspection_only_cap`（默认 59），而配置校验要求该上限低于 `band_high`（默认 60），因此不会产出 `high/critical`。
- `score_basis`：`risk_backed / inspection_only / unobserved`。
- `effective_score`：叠加有效人工反馈后用于消费面排序的值；`inspection_only` 反馈后仍不超过活动模型的上限（v4 默认 59）。`effective_band` 由有效分按活动模型阈值重新映射。
- `confidence`：`0–100` 或 `NULL`，独立于主分；所有可定位入口都会计算，仅无法定位的 `unobserved` 入口为 `NULL`。
- `profile_completeness`：`0–100`；`profile_status` 实际产出 `current / incomplete / stale`，`not_applicable` 仍仅存在于约束。
- `score_status`：证据变化可置 `stale`；worker 认领时置 `recompute_pending`，重算成功回到 `current`，超过重试上限置 `error`。
- `score_components`：四个分项各自的 `weight`、`applicable`、`rating`（展示用 1–5 投影；`exposure` 为 0–3 级并带 `scale_max=3`）、`normalized`（0–1 连续值）、`contribution`（对该入口 ceiling 的分数贡献）、证据 ID/摘要、`weakness.breakdown`（每条证据的强度、来源、角色、是否继承）与 `weakness.corroboration_bonus`、`inspection_value.breakdown` 逐因子得分，以及画像字段来源（`profile_fields`）和可选置信度。
- `reasons`、`missing_data`：用于解释和定位资料缺口；历史 `trigger_reason` 记录手动、任务、证据事件或模型回填来源。
- 全局解释接口同时返回 `business_impact`、活动 `feedback`、`effective_score` 与 `effective_band`。
- 任务候选另返回 `eligibility_status`、`task_fit`、`block_reason`、`coverage_state`、`next_action`、`needs_finding_review / refresh / rotation`、`recommended_actions`（含可用性、冷却截止时间和阻断原因）以及 `blocked_candidates`。

## 4. 当前评分模型

### 4.1 主分计算

每个分项先算出 0–1 的连续值 `normalized`（`rating` 只是便于界面比较的 1–5 展示投影），再按分支固定权重求和并乘以分支 ceiling：

```text
priority_score = ceiling × Σ( weight_i / 100 × normalized_i )
```

| 分支 | 触发条件 | 固定权重（合计 100） | ceiling |
| --- | --- | --- | --- |
| `risk_backed` | 存在当前弱点证据（活跃 finding、精确扫描候选或严格匹配风险情报） | `weakness 60`、`exposure 20`、`impact 10`、`inspection_value 10` | 100 |
| `inspection_only` | 无当前弱点证据，但入口可定位 | `exposure 20`、`impact 15`、`inspection_value 65` | `inspection_only_cap`（默认 59） |
| `unobserved` | 没有可用 host/URL/service 定位 | 无 | `NULL / insufficient_data` |

- **缺失分项记 0，不退出分母。** v3 按“适用权重合计”动态归一，只有 `inspection_value` 时所有入口都挤到 59，新增低评级分项还会让已有分数下降。v4 的权重是固定的分数份额，任何真实证据只会提高或保持分数，不会重算分母。
- **检查价值在上限内缩放，而不是事后截断。** `inspection_only` 的加权结果直接乘以 59，所以不同资料缺口得到不同分数，不会全部堆在上限；权重相同的两个入口按分项贡献自然拉开差距。
- **未知业务影响不阻止出分。** 未标注 `impact` 时该分项为 0 贡献；无影响标注的 `risk_backed` 上限为 90（可达 `critical`），`inspection_only` 上限为 50.15（可达 `normal`）。已标注的 `1/5` 视为中性 0，`2–5/5` 映射到 `0.25–1.0`。
- **同分排序。** 分数相同时 `risk_backed` 排在 `inspection_only` 前；`risk_backed` 并不保证永远高于每个 `inspection_only`（弱证据入口可能低于资料缺口极大的登录/管理入口），但高等级证据保持在 `high/critical` 区间。

### 4.2 当前规则表

`weakness`（0–1）：取当前仍有效的证据中最强的一条，加上有界佐证加分。

| 证据 | 取值规则 |
| --- | --- |
| finding 严重度 | `critical 1.0`、`high 0.9`、`medium 0.72`、`low 0.45`、`info 0.2`、未知 0.3 |
| finding 验证状态 | 持久化服务端 proof 通过则保留原值；未验证乘以 `0.85`，仍保留严重度顺序并触发人工复核提示 |
| 扫描候选 | 入口键精确匹配且 14 天内；`confirmed` 乘以 `0.8`，其他活跃状态乘以 `0.55` |
| 风险情报 | 严格匹配后的匹配评级 `4 -> 0.8`、`3 -> 0.55`、`2 -> 0.35`、`1 -> 0.2`；资产级继承的匹配评级先降一档，再映射并标 `inherited_from=asset` |
| 去重与佐证 | 按 `finding:<id>`、`candidate:<id>`、`risk:<cve>` 去重；除最强一条外，每条 `value ≥ 0.3` 的独立证据追加 `0.04`，最多计 2 条（上限 `+0.08`），总分封顶 1.0 |

`weakness.breakdown` 逐条记录来源、原始严重度/评级、验证或继承标记、`value` 与 `role=strongest / corroboration / not_counted`；重复导入同一条证据不会抬高分数。风险情报的匹配规则（CPE、产品、版本、厂商严格匹配）与 v3 相同：产品家族 2、精确产品 3、精确版本且版本兼容并满足 KEV / CVSS≥9 / EPSS≥0.5 才到 4。

`exposure`：资产级取 7 天内 HTTP 状态（2）和开放服务（3）的最高值；HTTP 入口按 7 天内直接状态记 2；服务工作键按 7 天内端口观测且 `open` 记 3，非开放记 0，过期不形成当前暴露。`normalized = rating / 3`（响应中带 `scale_max=3`）：开放服务可贡献该分项的全部权重，HTTP 响应贡献 2/3。

`impact`：入口级操作员标注的 `1–5` 级业务影响；必须有理由与操作者审计。`normalized = (rating - 1) / 4`；变更后入队重算。

`inspection_value`（0–100 原始分，最终 `normalized = raw / 100`，封顶 100）衡量“现在做一次最低成本的检查，预期能获得多少改变判断的新信息”：

| 因子 | 上限 | 计算规则 |
| --- | ---: | --- |
| `profile_gaps` | 60 | `缺失比例 × (0.5 + 0.5 × surface)`；`surface=1` 当前直接观测、`0.5` 仅有陈旧观测、`0` 无任何观测。没有观测时缺口只按一半计，因为下一步是成本更高的发现性探测 |
| `unresolved_fingerprint` | 15 | 有当前直接观测，但仍缺任一低成本可取回的字段：`http_status`、`page_title`、`web_technology`、`web_server`、`service_product`、`service_version`、`service_cpe` |
| `stale_evidence` | 15 | 入口带过期观测（`profile_status=stale` 或带有 `*_stale` 缺口） |
| `never_inspected` | 10 | 没有直接或陈旧观测，也没有当前扫描候选 |
| `high_value_surface` | 10 | 缺失比例 ≥ 25% 且标签或入口键含 `admin / login / console / portal` |
| `named_locator` | 5 | 没有当前观测，且定位符是主机名而非 IP；可直接做 HTTP/TLS 探测，无需先扫端口 |

同一入口同类别近期 `success_no_new_info` 动作且之后没有新证据时，整个 `inspection_value` 乘以 `0.35`；`blocked` 动作写入阻断原因。每个因子的 `value / points / max_points / reason` 以及冷却项都记录在 `inspection_value.breakdown` 中。可定位入口始终有检查价值，因此 `unobserved` 只用于无法定位的入口。

### 4.3 档位

| 分数 | 档位 |
| ---: | --- |
| 80–100 | `critical` |
| 60–79 | `high` |
| 35–59 | `normal` |
| 0–34 | `low` |
| 无数值 | `insufficient_data` |

`effective_band` 用相同阈值对有效分重新计算。上表是默认 active 配置（`asset-priority-v4`）的阈值；权重、`inspection_only` 上限、档位阈值、时效、冷却与多样性上限均从 `asset_priority_model_configs` 的活动版本读取，可通过新建版本后切换调整。2026-12-25 预演中 `inspection_only` 绝大多数落在 `low`（最高 35.19，仅 1 条进入 `normal`）：没有弱点证据的入口本就不应显示为高优先级，它们在同一档内由数值分数排序。

### 4.4 置信度

`confidence` 对所有可定位入口（资产级、HTTP、服务）生成，只描述当前证据质量，不参与 `priority_score` 与有效分；`locatable = false` 的入口保持 `NULL`。每个因子先取 1–5 级，再按权重计算 `(35×evidence_coverage + 25×source_reliability + 20×source_independence + 20×freshness) / 5`，结果四舍五入到 1 位小数：

| 因子 | 权重 | 评级来源 |
| --- | ---: | --- |
| `evidence_coverage` | 35 | `1 + 命中的证据族数量`，最高 5；证据族为直接观测、技术画像（完整度 ≥25）、finding、扫描候选、风险情报 |
| `source_reliability` | 25 | 取最强来源：仅定位符 1、画像/风险情报/未确认候选 2、未验证 finding 或直接观测 3、confirmed 扫描候选 4、server-verified finding 5 |
| `source_independence` | 20 | 当前以不同证据族数量作保守代理并封顶 4（完整来源谱系尚未持久化，因此不会给到满分 5） |
| `freshness` | 20 | 按入口最新相关证据时间：`<=24h` 5、`<=7d` 4、`<=14d` 3、`<=30d` 2、更旧或无时间戳 1 |

因此单个来源齐全的入口也有非零置信度；证据族越多、来源越强、越新，置信度越高。独立于主分的价值在于：低置信度提醒操作员“分数建立在薄证据上”，高置信度表示“证据覆盖和可靠性较好”，但不直接代表更危险。分项明细保存在 `score_components.confidence.factors`，界面详情展示数值与四因子评级。

### 4.5 技术画像完整度

完整度只判断字段是否存在，按入口类型使用固定权重：

| 入口/资产类型 | 字段与权重 |
| --- | --- |
| 资产级 Web 类 | `host_or_url 10`、`http_status 15`、`page_title 10`、`web_technology 20`、`service_product 15`、`service_version 15`、`tls_fingerprint 10`、`web_server 5` |
| 资产级 IP/端口类 | `host_or_ip 15`、`open_ports 20`、`service_product 20`、`service_version 20`、`service_cpe 15`、`tls_fingerprint 10` |
| 其他域名资产 | `host_or_domain 15`、`dns_record 15`、`web_technology 25`、`http_status 15`、`tls_fingerprint 15`、`web_server 10` |
| `web_endpoint` | 同上 8 项；接入 `page_title`、`technologies`、产品/版本、Server、TLS 与状态后，字段齐全可达 100% |
| `network_service` | `host_or_ip 15`、`open_ports 20`、`service_product 20`、`service_version 25`、`service_cpe 20` |

HTTP 与服务入口的 `score_components.profile_fields` 记录每个字段的 `present / source / status`。旧 `assets` 字段没有逐字段观察时间，因此同一来源内字段共享来源级新鲜度。

画像状态：`current` 表示字段齐全且没有过期来源；`stale` 表示至少一个附加的 HTTP/服务观测已超出时效（`missing_data` 会带 `http_observation_stale` / `service_observation_stale`）；其余为 `incomplete`。v4 下资产级、HTTP、服务三类入口都会按此规则产出状态；预演中 `current` 为 0，说明现有数据没有字段齐全的入口，并非状态未计算。

### 4.6 时效与证据

- 默认时效：HTTP 与服务直接观测 7 天；扫描候选 14 天；风险情报 30 天；允许最多 5 分钟时钟偏差。实际窗口来自 active 模型的 `freshness_hours`，冷却窗口来自 `cooldown_hours`。
- finding 不按固定年龄失效，只排除已关闭/误报/忽略/重复/风险接受；finding proof 持久化到 `finding_priority_proofs`，避免全局重算降级。
- HTTP 画像状态按 `asset_http_details.observed_at`；服务按 `asset_services.last_seen`；扫描候选按 `created_at`；风险情报按 `risk_intel_cves.updated_at`。
- 过期证据只退出当前适用项、标 stale 或提高检查价值，不把已有分数结构性清零。
## 5. 任务候选队列与 Agent 工具

### 5.1 候选来源与任务范围

`list_priority_entries` 只接收 `limit`（默认 10，最大 20），不接受外部 scope、企业 ID 或过滤 DSL。它从当前任务已批准的资产范围读取候选，再在返回前重新加载 scope 内资产详情。进入候选的资产需至少满足一项：尚未出现在 exploration anchor 事实中；有活跃 finding；有活跃扫描候选；评分状态为 `stale / recompute_pending / error`；命中每月覆盖轮换。评估前完整分页读取候选资产集，`limit` 只截断最终返回，全部已评估入口的派生快照仍会 upsert。

### 5.2 覆盖轮换

资产存在 exploration fact anchor；按“资产 ID + 当前年月”哈希约 5% 进入轮换；该任务最近 30 天没有对该资产的 priority decision；资产级评分不存在或 `scored_at` 早于 30 天。轮换仍由候选查询控制，Planner 注入区块本身不发起重算。

### 5.3 当前排序

1. `finding_review`；2. `uncovered_candidate`；3. `refresh_candidate`；4. `rotation_candidate`；然后按 `eligible` 在 `blocked` 前、`effective_score DESC NULLS LAST`、同分 `risk_backed` 在 `inspection_only` 前、画像完整度升序（资料更缺者优先补全），最后以 `label / asset_id / entry_kind / entry_key` 稳定排序。`applyPriorityDiversity` 在 Top 中先把每个资产最多 2 个入口提到前面，再补其余候选，避免单资产多端口占满队列。

`blocked` 不进入可执行候选名次：`splitPriorityCandidates` 将其放入单独的 `blocked_candidates`，带 `block_reason`。`eligibility_status=blocked` 目前来自同入口同动作近期记录 `result=blocked`；scope 外资产仍不返回。执行层继续重新校验授权。

### 5.4 推荐动作与闭环

静态映射为：活跃服务端验证 finding -> `review_finding_evidence`；Web 入口 -> `refresh_http_observation`；网络服务 -> `refresh_service_fingerprint`；资产入口 -> `review_profile_gaps`。每项带成本、风险、前置条件和停止条件，并按当前入口过滤出的动作记录附加 `available / cooldown_until / blocked_reason`。

动作结果记录在 `asset_entry_action_log`：`score_id / asset_id / entry_kind / entry_key / task_id / action_type / check_categories / result / planned_at / executed_at / new_evidence_ids / 新事实、候选、finding 数 / duration_ms / cost_units / error_text`。写入新证据触发增量重算；`success_no_new_info` 触发同入口同类别的检查价值降温；`blocked` 在当前策略阻断回读中作为解释信息。任务运行中的可执行工具由 `agent/asset_priority_action_log.go` 自动包装写入：调用前按输入解析目标，调用后合并返回结果中的精确入口（例如 `report_finding` 的 traffic snapshot URL），按证据水位变化与结果计数区分 `success / success_no_new_info / blocked / rate_limited / failed`；triage 模式与只读工具不写日志。HTTP `GET/POST /api/asset-priorities/actions` 继续作为外部执行包装和手动补录入口。

后台 runner 同样自动写入，不依赖 Agent 调用工具：原生扫描在 `CompleteScanWorkForNode` 事务提交后按批内资产观测生成入口动作，引擎归类为 nuclei/vuln/poc → `review_finding_evidence`、nmap/naabu/masscan/zmap/rustscan/portscan/fingerprintx → `refresh_service_fingerprint`、httpx/katana/rad/ffuf/trufflehog 等 → `refresh_http_observation`、subfinder/dnsx/urls/gau 等 → `review_profile_gaps`，其余 → `run_scan_job`；有事实或候选记 `success`，批次失败且无新证据记 `failed`，成功但无新信息记 `success_no_new_info`。自动只读风险验证写入 observation 时记 `review_finding_evidence` 的 `success` 并附 observation ID，失败按错误码映射 `rate_limited / blocked / failed`；POC 验证 `confirmed` 记 `success` 并附 candidate 证据与计数，`not_reproduced` 记 `success_no_new_info`，`inconclusive`/作业失败/授权阻断记 `failed` 或 `blocked`。动作 ID 分别为 `scan-job:<job>/run:<run>`、`risk-verify:request:<id>`、`risk-poc:validation:<id>`，同一次执行只记一条。

### 5.5 工具与 Planner 主动注入

- `list_priority_entries(limit)`：评估并保存候选，返回候选、`blocked_candidates`、计数和截断标记。
- `get_priority_explanation(score_id)`：读取保存的分项、证据、画像字段来源、缺口、raw/effective 与时间，并再次校验任务 scope。
- `record_priority_decision(score_id, decision, reason, action_id?)`：追加 `selected / skipped / outside_queue` 审计快照。
- 每轮 Planner 上下文末尾由 `priorityCandidatesBlock` 注入已保存 Top 5（可配置 5–8），读取有效分、依据、缺口、推荐动作、近期动作/冷却和最近决策；不触发同步重算。近期被阻断的候选标 `BLOCKED`，只作解释。注入内容仍受当前批准 scope 查询约束。

## 6. 证据、反馈与刷新

### 6.1 证据来源

- finding：通过 `findings.asset_ids` 或 `finding_asset_refs` 关联，排除关闭/误报/忽略/重复/风险接受。入口归属优先用 traffic snapshot 绑定的 URL：HTTP 要求绑定 URL 与观测 URL/FinalURL 归一后相等；服务要求解析出的 `host:port/protocol` 与入口键一致。没有更窄绑定且父资产本身就是该入口时允许受控继承，证据标 `inherited_from=asset`。服务端 proof 持久化在 `finding_priority_proofs`。
- 扫描候选：要求非 duplicate、活跃状态、同公司 job，且 HTTP URL 或服务键精确相等；14 天时效。
- 风险情报：从 `risk_intel_cves.matched_assets` 读预关联资产，再按入口观测到的 CPE、产品/版本、HTTP Server、TLS、技术栈等做严格匹配；资产级继承产品在 HTTP 子入口命中时降一档并标 `inherited_from=asset`。CVE 命中只作为支持信号。
- 操作员标注：按入口身份保存，任务内写入再次校验 scope。

v3 对同一入口同一分项取最高等级；v4 的 `weakness` 改为“最强一条 + 有界佐证加分”，仍不重复计同一条证据。证据 ID 与摘要留在 `score_components / reasons`；没有独立 signal 分组表或来源独立性识别，佐证加分只按去重后的证据条数封顶，不推断来源是否真正独立。

### 6.2 排序反馈与有效分

`key +8 / false_positive -15 / defer -25`。`effective_score` 对原始分加调整后夹在 `0–100`，且 `inspection_only` 反馈后仍不超过活动模型的 `inspection_only_cap`（v4 默认 59）；不修改原始分或历史。新反馈撤销旧反馈；API 默认 `defer` 7 天、其他 14 天，数据库允许 1 小时至 180 天，UI 提供 7/14/30/90 天。以下消费面统一使用有效分：资产列表摘要与列、`sort=priority`、档位筛选与 `PriorityBandCounts`、`TopPriorityAssets`、公司 Top、详情/解释接口、任务候选和 Planner 注入。撤销或过期在下次读取立即恢复。

### 6.3 失效、重算与历史

数据库触发器在资产关键画像、`asset_http_details`、`asset_services`、`findings`、`finding_asset_refs`、`scan_candidates`、`risk_intel_cves.matched_assets`、业务影响标注和动作新证据变化后，把资产合并入 `asset_score_recompute_queue`（按资产一行、追加 reasons、保留 `last_dirty_at`）。服务 singleton `asset-priority-recompute` 每 15 秒认领批次，重算后完成；重算期间再次变脏会保留并重新排队。失败按 15 秒起指数退避，最多 5 次后现有快照标 `error`，等待新事件或手动刷新恢复。启动时 `EnqueueAssetPriorityModelBackfill` 会把没有当前模型分数行的外网资产排入回填；`EnqueueAssetPriorityConfidenceBackfill` 会按一次性标志 `confidence_v2_backfill` 把全部外网资产排入一次置信度回填，使已有评分行的 `confidence` 无需等待新证据即可补齐。

评分写入内容变化时追加 `asset_entry_score_history` 并记录 `trigger_reason`；相同内容重复重算复用 `score_id` 且不追加重复历史。模型升级覆盖旧行前，把旧模型快照存入 `asset_entry_score_shadow`，便于离线比较覆盖率、档位迁移和排序变化。

## 7. 页面与 API

### 7.1 资产页

- 外网六类资产显示有效分、有效档位与 `score_basis`；`inspection_only` 以中性“待补查”表达，不采用高危配色。无行显示 `—`。
- 分数与分项评级保留 1 位小数（整数不带 `.0`），否则 v4 的连续分在列表里会被四舍五入成同样的整数而看不出差别；资产详情分项显示 `rating/scale_max`，`exposure` 因此显示为 `x/3`。
- `sort=priority` 按有效分降序，NULL 靠后，同分 `risk_backed` 优先，再按 stale、时间、ID 稳定；栏筛与侧栏数量使用同一 LATERAL 与有效档位。
- 外网页头“Update asset priorities”和单资产刷新保留为立即重算兜底；后台 worker 自动处理证据变化与模型回填。
- 资产详情列出入口，显示 raw/effective、反馈调整、四分项、画像完整度、字段来源与状态、理由、业务影响、动作冷却/阻断及入口列表；评分区显示 `confidence` 数值，并可展开查看四个置信度因子（Coverage / Source / Evidence / Freshness）的 1–5 评级。
- 公司详情 Top 资产返回并使用 `effective_score / effective_band / score_basis`。

### 7.2 主要 HTTP 接口

| 方法 | 路径 | 行为 |
| --- | --- | --- |
| GET | `/api/asset-priorities` | 全局入口快照与有效分；支持 `asset_id`、`company_id / unassigned`、`limit / offset` |
| POST | `/api/asset-priorities/refresh` | 同步重算所选范围或单资产，作为兜底；`Operate` |
| GET | `/api/asset-priorities/actions?asset_id=...` | 读取资产动作历史；`View` |
| POST | `/api/asset-priorities/actions` | 执行包装写入动作结果，触发证据重算/冷却；`Operate` |
| GET | `/api/asset-priorities/{scoreID}/history` | 评分历史与触发原因 |
| GET/PUT | `/api/asset-priorities/{scoreID}/business-impact` | 操作员业务影响 |
| GET | `/api/asset-priorities/{scoreID}/business-impact/history` | 业务影响历史 |
| GET/POST | `/api/asset-priorities/{scoreID}/feedback` | 排序反馈 |
| POST | `/api/asset-priorities/feedback/{feedbackID}/revoke` | 撤销反馈 |
| GET | `/api/asset-priorities/models` | 列出版本化评分配置、active 与 shadow 版本 |
| POST | `/api/asset-priorities/models` | 校验并保存新的非 active 模型版本；`Operate` |
| POST | `/api/asset-priorities/models/activate` | 切换 active/shadow 并排队全量重算；`Operate` |
| GET | `/api/asset-priorities/shadow` | active 与 shadow 双算对比：空分、rescue/lost、basis/档位迁移、Top K 重叠 |
| GET | `/api/asset-priorities/calibration` | 动作与反馈校准指标、结构化建议、最近评估快照 |
| GET/POST | `/api/tasks/{id}/priority-entries`、`.../refresh` | 任务 scope 候选读取/重算 |
| GET | `/api/tasks/{id}/priority-decisions` | Planner 决策审计 |

## 8. 数据模型

### 8.1 `asset_entry_scores`

- 主键 `score_id`，唯一键 `(asset_ref_id, entry_kind, entry_key)`，只读写 `asset_refs.plane='external'`。
- 保存 `priority_score / priority_band / score_basis / confidence / profile_completeness / profile_status / score_status / 三组 JSON / model_version / profile_model_version / evidence_updated_at / scored_at`。
- upsert 保持 `score_id` 稳定；只有内容变化才新增历史。任务重算与全局重算写同一行，finding 服务端 proof 已持久化，不受重算上下文影响。

### 8.2 历史、队列与审计表

- `asset_entry_score_history`：追加式完整评分快照与 `trigger_reason`，触发器禁止修改/删除。
- `asset_entry_score_shadow`：升级前旧模型快照，唯一键包含模型版本，用于离线对比。
- `asset_entry_shadow_scores`：在线双算结果，按 `(score_id, shadow_model_version)` 保存 active/shadow 分数、档位、basis、差值、分项与缺失字段。
- `asset_priority_model_configs`：版本化评分配置；`active` 与 `shadow` 各有 partial unique index。内置默认 active=`asset-priority-v4`、shadow=`asset-priority-v3`，`asset-priority-v2` 保留为历史回放；active 版本不可修改。schema 会幂等写入 v2/v3/v4 三行配置，默认切换由下一行的标志位只执行一次。
- `asset_priority_schema_flags`：记录一次性 schema 动作（当前包含 `model_v4_default` 与 `confidence_v2_backfill`）。有 `model_v4_default` 后，重启不会把操作员重新激活的 v3 或自定义版本改回 v4；只有当前 active 为空或仍是 v3 时，升级才会自动切到 v4 并把 shadow 调整为 v3。`confidence_v2_backfill` 保证置信度回填只入队一次，重复启动不会重复排队。
- `asset_priority_calibration_runs`：周期校准评估快照，保存评估时间、active 版本、状态、动作总数与完整建议 JSON。
- `asset_entry_business_impact` 与其 history：业务影响当前值及追加历史。
- `asset_entry_priority_feedback`：带 verdict/reason/model_version/expires_at/revoked_at，读取最新有效一条。
- `asset_priority_decisions`：追加式 Planner 决策快照。
- `finding_priority_proofs`：持久化服务端 finding proof。
- `asset_score_recompute_queue`：资产级合并队列，保存 reasons、attempts、last_error、available_at、租约 `claimed_at/claimed_by`。
- `asset_entry_action_log`：入口动作结果日志；新证据写入触发器入队；入口身份可与 `score_id` 解析互补。

### 8.3 列表聚合口径

资产列表、`AttachAssetPriorities`、`PriorityBandCounts`、`TopPriorityAssets` 使用同一“每资产最佳入口”LATERAL，但排序键改为有效分：有效分非空优先、降序、同分 `risk_backed` 优先、stale 只在同分后置、再按 `scored_at / score_id`。`unscored` 表示没有评分行，`insufficient_data` 表示有评分行但无法定位。
## 9. 内网资产公司归属硬约束

内网 IP 和单标签主机名会在不同公司重复，`unassigned` 不能当作跨企业共享池。当前实现：

- `network_scopes`、`ad_forests / ad_domains`、`intranet_hosts / intranet_host_addresses`、`host_directory_bindings`、`intranet_identities / services / apps / endpoints / nat_views`、`ad_acl_entries`、`adcs_authorities / templates`、`ad_ous`、`ad_gpos` 的 `owner_scope_id` 必须是 `kind='company'`；
- `asset_refs`、`asset_plane_sources`、`asset_observations`、`asset_relations` 在内网 plane 上同样由触发器拒绝非公司归属；
- 迁移 `0124_intranet_asset_company_binding.sql` 在发现已有未归属内网记录时会中止并列出表名，要求人工先完成归属，不做猜测；
- 这一约束独立于优先级评分；优先级当前只覆盖外网。

## 10. v3/v4 优化设计、落地结果与边界

> 10.1 是上线前基于 v2 的线上快照，保留为问题依据；10.2 起因 v3 落地而新增；10.4.7 记录 2026-12-25 落地的 v4 评分模型；10.4.8 记录同日补齐的全入口置信度、置信度一次性回填与后台原生扫描/自动风险验证/POC 验证动作日志。P0、v3 双分支评分、有效分统一、重算队列、动作记录/冷却、Planner 注入、执行层与后台自动动作日志、全入口置信度、版本化模型配置、在线影子双算与切换、周期校准建议和快照均已落地；v4 在其上修复动态归一造成的分数堆积与不单调，并把检查价值改为按可操作缺口排序。仍受数据与接入范围限制的部分见第 1.2 节与 11.1 节。

### 10.1 线上核实：为什么大量入口算不出

2026-12-24 对线上库做了只读统计，用来确认空分到底卡在哪里。数量会随数据变化，但下面的结构性问题在样本里很清楚。

| 入口类型 | 入口数 | 有数值 | 空分 |
| --- | ---: | ---: | ---: |
| `asset` | 1781 | 108 | 1673 |
| `web_endpoint` | 369 | 0 | 369 |
| `network_service` | 359 | 0 | 359 |
| 合计 | 2509 | 108（4.3%） | 2401（95.7%） |

把 2509 条评分的分项适用情况展开后，空分原因很集中：

| `weakness` | `exposure` | `impact` | 入口数 | 结果 |
| --- | --- | --- | ---: | --- |
| 不适用 | 不适用 | 不适用 | 1309 | 没有任何适用分项，空分 |
| 不适用 | 适用 | 不适用 | 1076 | 只有暴露分，覆盖权重 30 < 60，空分 |
| 适用 | 适用 | 不适用 | 108 | 唯一实际出分的组合：60 分 84 个、52.5 分 24 个 |
| 适用 | 不适用 | 不适用 | 16 | 已有关联弱点，但权重 50 < 60，仍然空分 |

`impact` 在线上没有任何标注，且 2401 个空分里有 1877 个持久化状态是 `current`、只有 524 个是 `stale`。这说明多数空分是规则算出来的，不是资料过期造成的，补自动重算本身不会让它们变成有分。具体有五个问题：

1. **60 分门槛实际上只放行“弱点 + 暴露”。** 当前只有 `weakness` 和 `exposure` 同时适用（权重 80）才稳定过线；`weakness` 单独 50、`exposure + impact` 50 都过不了线，而 `impact` 当前 0 条标注。`coreApplicable` 又把只有业务影响标注的入口排除在外。
2. **“没有弱点证据”被等同于“没有可排的东西”。** 1309 个入口没有任何适用分项，1076 个只有当前暴露；它们并不一定安全，只是还没有发现或关联到弱点。v2 只衡量已有风险证据的大小，没有衡量“下一步去哪里最容易得到新信息”，所以最需要补资料的入口反而全部不可见。
3. **已有弱点也可能被算成空分。** 16 个入口有弱点证据，只因没有当前适用的暴露分且未标注业务影响，归一权重只有 50，就被清空分数。证据越少越不可见，与“优先去查资料最少、最可疑的地方”相反。
4. **入口级证据链是断开的。** 369 个 `web_endpoint` 和 359 个 `network_service` 全部为空：HTTP 入口只接受 URL 完全匹配的扫描候选（线上 `scan_candidates` 为 0），既没有传入风险情报做匹配，也不会从 finding 得到任何弱点；服务入口只认扫描候选或服务自身的产品/版本情报，产品、版本、CPE 画像又大量缺失。资产级 finding 和画像弱点不会按规则传到它的子入口。
5. **有分数也几乎没有区分度。** 108 个有分数入口全部是资产级，弱点评级全是 3，只因为暴露评级是 3 或 2，得到 60 和 52.5 两个值；没有 `critical`、也没有 `low`。Top K 只能靠平局规则拆开，无法真正比较“先看哪个”。

这组数据说明问题不在单一字段漏算，而在分数语义和证据传导：当前分数实际上回答的是“已有弱点且当前暴露，风险证据有多强”，还没有回答“下一步最值得检查哪个入口”。下面的设计同时处理三件事：让分数始终对应最新资料、让已观测入口都有可比较的检查优先级、让少数有分数的高风险入口保持区分度。

### 10.2 设计目标与原则

当前实现已经能算出部分“弱点 + 暴露”的分数，但还没有把它变成 Planner 和操作员的默认起手动作，也没有覆盖尚未检查的入口。已核实的断点有六处：空分门槛只放行一种组合；入口级证据链断开；Planner 的工具要模型自己想起来调用；证据变化只标 `stale`，不自动重算；HTTP 入口画像恒缺一半字段，最高只有 40%；反馈修正只在全局解释接口生效，动作执行后也没有结果回流。结果是分数虽然存在，排序不一定反映最新资料，大多数入口没有分，有分的入口又挤在少数几个值上。

下一阶段的目标是让优先级进入“看哪个 → 做什么 → 结果如何 → 重新排序”的闭环，并遵循这些原则：

- **优先级只回答检查顺序。** 它表示基于现有证据下一步更值得先看哪个入口，不等于漏洞概率、入侵概率或授权依据。执行动作仍由现有 scope、策略和审批重新校验。
- **已观测入口应当有分。** 只要入口有可用的定位与可执行的下一步，就应给出数值；`insufficient_data` 只留给无法定位或无法形成任何检查价值的入口。“还没查”与“没有资料可查”要分开。
- **风险证据与检查价值分开表达。** 两者都进入同一个 `priority_score` 用于排序，但必须带 `score_basis` 区分：`risk_backed`（有弱点证据）可以进入高、严重档；`inspection_only`（只有暴露与资料缺口）表达“值得补查”，不得高于 `normal`，避免把没查过误读成高危。
- **风险证据优先于检查推测。** 有确认或关联弱点的入口不会被纯资料缺口系统性压下去；反过来，资料最空不等于风险最高，只说明信息增益可能更大。
- **评分只读证据，不发起动作。** 自动重算只重读数据库已有证据，采集由任务动作完成；两者分开计时、分开报错。
- **原始判断与人工修正分开。** `priority_score` 是模型判断，`effective_score` 是叠加人工反馈后的排序依据；每个消费面都能看到两者及差值来源。
- **完整度、置信度与优先级继续分开。** 完整度低说明“还不了解”，不直接等于“更危险”或“更安全”。
- **每项优化都要能被指标检验。** 除采纳率和发现率外，还要看数值覆盖率、最高分并列比例与区分度；没有可量化收益的权重或规则调整不进入默认模型。

### 10.3 P0：打通决策链路与数据质量

P0 四项互相独立，可以并行实现。目标是不改评分公式，先把现有分数可靠地送到决策者面前并保持最新，为 P1 模型准备干净、可追溯的输入。P0 单独上线不会消除 10.1 的大部分空分，空分由 P1 解决。

#### 10.3.1 Planner 每轮主动注入候选

上线前现状：`list_priority_entries`、`get_priority_explanation`、`record_priority_decision` 已注册，但只有模型主动调用时才出现；模型不调用就只能凭记忆决定下一步，表现为“看到哪算哪”。

设计：

- 每轮组装 Planner 上下文时，沿用 `plannerSituational`、`coverageLedgerBlock` 的注入方式，追加只读区块 `priorityCandidatesBlock`。数据来自与 `list_priority_entries` 相同的候选查询，默认取 Top 5（可在 5–8 内按任务预算调整），只读已保存快照，不触发同步重算。
- 每条候选包含：名次、入口标签与 `score_id`、分数（有反馈时为 `effective_score`）与档位、评分状态、最多 3 条主要原因、关键资料缺口、推荐动作及其成本/风险/停止条件、该入口最近一次决策和动作结果（例如“2 小时前 refresh_service_fingerprint：无新信息，冷却至 12-27”）。
- 区块附带明确的使用要求：本轮准备选择新的检查目标时先对照候选；选择区块内入口时用对应 `score_id` 调用 `record_priority_decision(selected)`；选择区块外目标时记录 `outside_queue`，并写明它比队列 Top 更值得先查的理由。对同一目标、同一验证链的连续跟进不强制经过候选。
- 出现条件：任务已有批准 scope 且候选非空。纯汇总、纯报告或没有新目标选择环节的轮次省略该区块。P1 的 v3 上线前，区块如实展示 `insufficient_data` 及首要原因与资料缺口，此时主要起“补资料清单”作用；数值排序要等 v3。
- 注入只提供默认排序和解释，不改变授权与执行门禁。Planner 不选任何候选是合法结果，但会进入 `outside_queue` 审计和采纳率统计。
- 与覆盖账本的分工：`finding_review` 等覆盖账本已有信号保持原优先级，区块在每条候选上标注来源，避免把“账本还没覆盖”与“分数高”当成同一件事。

验收：在回放或线上样本中统计新目标选择带 `record_priority_decision` 的比例、区块内 Top 5 的 `selected` 比例、`outside_queue` 理由是否具体可复核；注入带来的上下文增长要有实测上限。

#### 10.3.2 自动增量重算

上线前现状：证据变化触发器只把已有评分标 `stale`；重算靠页面按钮、`POST /api/asset-priorities/refresh` 或任务候选/任务重算；手动全量按每页 200 个资产同步遍历。

设计：

- **待办表。** 新增持久化队列表（如 `asset_score_recompute_queue`），以 `asset_ref_id` 为合并键：同一资产尚未算完时再次变脏，只更新 `last_dirty_at` 并追加原因，不重复排队。记录 `first_dirty_at / last_dirty_at / reasons / attempts / last_error / claimed_at`。
- **入队来源。** 沿用现有失效触发器覆盖的事件：资产关键画像字段、`asset_http_details`、`asset_services`、`findings`、`finding_asset_refs`、`scan_candidates`、`risk_intel_cves.matched_assets`；补充业务影响标注、资产合并、公司归属变化，以及 P2 动作产生的新证据。触发器继续负责置 `stale`，同时入队。
- **异步 worker。** 按服务进程内现有 ticker 调度器模式（同 `server/asset_probes.go`、`server/asset_completion.go`）启动：分批认领、按资产重算并 upsert、完成后删除待办。重算期间再次变脏的资产在完成后重新入队。失败写入 `last_error` 并按退避重试，超过上限转为 `error` 状态，等待下一次事件或人工重算恢复。
- **单一评估入口。** 手动刷新、任务候选、异步 worker 共用同一个“重算资产及其全部入口”的函数，并要求它在没有任务上下文时也能得到确定结果。
- **把验证状态变成证据。** 当前任务内重算可凭服务端 finding proof 把入口写到更高分，随后全局重算又把同一行写回未验证分。修复方向是把“该 finding 已通过服务端 proof 验证”保存为证据本身（验证状态、时间、方式），评分只读证据，不再取决于这次重算是否发生在任务里。这样异步重算不会降级已验证结论，也不需要把重算上下文算进主分。
- **触发原因可区分。** 写入评分历史时显式记录 `trigger_reason`（`manual`、`auto_evidence`、`task_candidate`、`backfill` 等），替换现在全局重算仍落表默认值 `planner_recompute` 的做法。
- **状态语义。** 读取侧区分：`current`（证据新鲜且已完成）；`recomputing`（已入队未完成，继续显示上次分数并标注计算中）；`stale`（证据已变未完成，或证据超龄）；`insufficient_data`；`error`（重算失败，带最近错误时间）。列表优先级单元格与资产详情都展示“计算中 / 待更新 / 失败”。
- **手动刷新。** 页面“Update asset priorities”保留为立即重算的兜底入口，大批量可改为入队后轮询进度，不再阻塞请求。

验收：变脏后的入队覆盖率、从变脏到完成重算的延迟（建议入队 ≤ 10 秒、单资产 P95 ≤ 5 分钟）、`stale` 滞留时长、worker 失败率与自动恢复率；重复事件不产生重复计算。

#### 10.3.3 修复 HTTP 画像并记录字段来源

上线前现状：`web_endpoint` 画像固定只填 `host_or_url / http_status / tls_fingerprint / web_server`，标题、技术栈、产品、版本恒缺，完整度最高 40%；所有字段只判断非空，没有来源、时间和置信层级。

设计：

- 先补齐字段来源：`asset_http_details` 已有的标题、技术栈、Server、证书等结构化观测接入画像，缺列则加列或结构化字段，不从原始响应自由文本里猜。字段齐全的 HTTP 入口应能达到 100% 并产出 `current`。
- 画像模型升级为 `asset-profile-v2`：每个字段记录值、来源（直接 HTTP 观测 / 服务指纹 / 被动索引 / 导入 / 人工）、观测时间、观测方式和置信层级。置信层级至少区分：精确版本（来自可解析的版本字段）、版本范围（如 `Apache/2.4` 只知道主次版本）、产品家族（只知产品不知版本）、推断（由间接线索得出）。
- 完整度权重区分字段的信息量与获取成本；主分匹配只接受精确证据，版本范围只用于风险情报的兼容范围匹配，并在理由中注明是范围匹配。
- 字段级新鲜度：每个字段按来源使用各自的时效（见 10.4.6），汇总为 `fresh_fields / stale_fields`；过期的是字段本身，不把整个入口一刀切标旧。
- 前端详情显示字段表：值、来源、时间、置信层级、是否过期。

验收：HTTP 入口完整度不再有 40% 天花板；字段来源可追溯到具体观测记录；相同证据重算得到相同分数与理由。

#### 10.3.4 统一反馈与有效分的生效范围

上线前现状：`effective_score` 只在 `GET /api/asset-priorities` 和资产详情计算；资产列表摘要、排序筛选、公司 Top、Planner 队列都用原始 `priority_score`，人工反馈在这些地方不生效。

设计：

- 抽出唯一的“入口有效分”计算与聚合路径，以下全部走同一口径：资产列表优先级列、`sort=priority`、档位筛选与计数、`PriorityBandCounts`、`TopPriorityAssets`、资产详情、Planner 候选与注入区块。
- 语义固定：展示分数、档位和排序名次都取 `effective_score`；模型原始 `priority_score` 与模型档位在详情、解释接口和 Planner 区块中并列展示，写明调整值、反馈原因、操作者和到期时间。
- 反馈过期或被撤销后自动回到原始分，下一次读取即生效，不需要重算，也不写评分历史。
- 同一资产的“最佳入口”继续按有效分选出；某入口被 `defer` 降权后，资产摘要自然落到下一个入口。

验收：写一条反馈后，列表列、排序、档位计数、公司 Top、Planner 候选五处同时反映同一顺序；撤销或到期后同时恢复；原始评分与历史不被反馈改写。

### 10.4 P1：评分模型 v3（检查优先级，历史设计）

P1 直接解决 10.1 的 2401 个空分与区分度问题，依赖 P0 的画像字段和自动重算提供干净输入；P2 上线后再把动作结果与冷却接入检查价值。P1 不改授权和执行门禁，弱点、暴露、影响的评级映射先沿用 v2，避免一次改动同时动两个变量。v3 的权重与动态归一只在 `asset-priority-v3` 回放配置下使用，当前默认模型与公式见第 4 节和 10.4.7。

#### 10.4.1 输出字段与分数语义

- 对外仍然只有一个排序分 `priority_score`（0–100）和 `priority_band`，不新增页面或 Tab；新增 `score_basis`，取值：
  - `risk_backed`：存在当前弱点证据（活跃 finding、精确匹配的扫描候选或严格匹配的风险情报）；
  - `inspection_only`：没有当前弱点证据，按暴露和资料缺口评估“值得补查”的程度；
  - `unobserved`：没有可用定位（入口键/主机）或无法计算任何检查价值，此时 `priority_score=NULL`、档位 `insufficient_data`。
- 列表、详情、解释接口与 Planner 候选都显示 `score_basis` 和分项，让“因为有弱点”和“因为还没查”一眼可分。`inspection_only` 在 UI 用中性色和“待补查”文案，不使用高危配色。
- 分数统一解释为“下一步检查优先级”：`risk_backed` 回答风险证据指向哪里，`inspection_only` 回答哪里最可能通过一次低成本检查获得新信息。两者都不等于漏洞确认，也不替代授权。
- `confidence`、`profile_completeness` 继续独立。`inspection_only` 分数低只表示现有资料看检查收益靠后，不表示安全。

#### 10.4.2 新增“检查价值”分项

v2 只衡量已有证据指向的风险大小，资料越少越容易空分，导致最需要补资料的入口反而排不上来。v3 增加分项 `inspection_value`（0–5 评级），回答“这个入口再做一次低成本检查，有多大机会获得改变判断的新信息”：

- 关键字段缺失：按信息增益加权，如精确版本、产品、TLS、认证入口、管理后台、技术栈、页面标题；拿不到或与下一步动作无关的字段不加分。
- 检查缺口：从未检查，或只做过低分辨率动作（如只探端口未取指纹）。P2 之前用证据时间与已有候选/扫描记录估算，P2 之后改用动作记录。
- 证据陈旧：超过对应来源的时效 SLA（见 10.4.6）。
- 潜力线索：非标准开放服务、HTTP 可访问但没有技术栈、证书主题或 SAN 与主机名差异等只从已有证据可读的信号。
- 可执行性：存在低影响、低成本且当前授权内可执行的下一步动作；近期同类动作无新信息时降低该项（P2 接入冷却后生效）。
- 反向修正：同一入口同类检查刚做过且没有新信息时扣减；确认过的基础信息不再重复计为缺口。

#### 10.4.3 综合分、门槛与 `insufficient_data`

用一个分两条分支的计分规则替代当前“只看适用权重是否到 60”的门槛。下表的权重是影子回放的初始值，最终值经 10.4.5 的影子回放与 10.5.4 的周期校准后冻结到 `asset-priority-v3`：

| 分支 | 触发条件 | 参与分项与初始权重 | 分数规则与上限 |
| --- | --- | --- | --- |
| `risk_backed` | 存在当前弱点证据 | `weakness 45`、`exposure 25`、`impact 15`、`inspection_value 15` | 适用分项加权归一并映射到 0–100，未知分项退出分母；可到 `critical / high` |
| `inspection_only` | 没有当前弱点证据，但入口可定位 | `exposure 25`、`impact 15`、`inspection_value 15` | 同样按适用分项加权归一，结果上限 59（最高 `normal`）；不套用 60 权重门槛 |
| `unobserved` | 没有可用定位，或无法计算检查价值 | 无 | `NULL / insufficient_data` |

- 因为 `inspection_value` 对任何可定位入口都适用，`risk_backed` 分支下“只有弱点、暴露缺失”也有 45 + 15 = 60 的覆盖，16 个有弱点却空分的入口可以得到数值；`inspection_only` 分支下只有当前暴露甚至暴露不新鲜的入口也由检查价值出分，不再返回空分。没有观测但仍可定位的资产同样会得到不高于 59 的“待检查”分，用来驱动资料补全。
- `insufficient_data` 只表示无法定位或没有可执行的检查价值，不再表示“缺弱点证据”或“资料不全”。按 10.1 的线上快照，除定位缺失的异常记录外，2509 个入口都应得到数值；实现后以实际覆盖率验收。
- `inspection_only` 封顶 59 是硬约束：没有风险证据就不能显示为 `high` 或 `critical`。有弱点证据的入口无论分数高低都保留 `risk_backed` 标记，不因资料完整度被降成检查推测。
- 业务影响未知继续退出分母、不按 0 分计，也不再是出分前置条件；业务影响已标注时参与加权。影子回放要同时比较“直接加权”和“作为档位调节项”两种方案，避免标注低影响反而稀释已有的高危弱点证据；默认不把业务影响当作 `risk_backed` 的出分前置条件。
- 同一分数下排序时 `risk_backed` 排在 `inspection_only` 前，避免纯资料缺口在并列时压过有证据的入口。
- 分数保留可解释分项、评级、权重、证据来源和 `score_basis`。评级映射与权重分离，后续校准只改配置并升模型版本。

#### 10.4.4 修复入口级证据传导

10.1 里 728 个 Web 与服务入口全部空分的直接原因是证据传不到入口。v3 按“直接证据优先、资产级证据受控继承”补齐：

- **直接证据：** 带 URL 或 `host:port/protocol` 的结构化 finding 归属先映射到完全一致的入口；扫描候选继续要求 URL 或服务键精确相等；风险情报继续按入口观测到的产品、版本、CPE、Server、技术栈做严格匹配。
- **HTTP 入口接入风险情报：** 当前 HTTP 入口评分没有传入风险信号，只检查扫描候选。补齐后，HTTP 入口用自身观测到的 Server、技术栈、TLS 证书产品/版本参与匹配；产品家族匹配给较低评级，精确版本且满足高危条件才升档，并标注证据来自 HTTP 观测。
- **资产级证据受控继承：** 资产级入口继续取该资产所有证据的最高分。子入口只继承能对应上的资产级证据：finding 必须引用该 URL 或服务，或资产本身就是该端点；产品/版本类风险情报必须与子入口自身观测一致。继承项标 `inherited_from=asset` 并比直接证据低一档，不对同一资产的其它未观测端口“连坐”加分。
- **证据说明：** `score_components` 记录每条弱点是直接证据还是继承证据、匹配字段与匹配类型；`get_priority_explanation` 和详情展示这一区别。

#### 10.4.5 模型版本、配置与影子运行（落地结果）

- 评分与画像已分别写 `model_version`（当前默认 `asset-priority-v4`）、`profile_model_version=asset-profile-v2`；历史用 `trigger_reason` 区分来源。算法、两分支权重、`inspection_only` 上限、档位阈值、证据时效、冷却与多样性上限全部来自 `asset_priority_model_configs` 的活动版本；SQL 有效分计算通过 `asset_priority_active_config()` / `asset_priority_config_number()` 读取同一配置，agent 侧有效分通过 `priorityEffectiveScoreWithConfig` 使用同一份活动配置，Go 与 SQL 口径一致（`db` 包中早期硬编码 59/80/60/35 的未使用 Go 辅助函数已移除，避免配置修改后出现第二套口径）。
- 每次重算会用 active 配置产出 live 分数，同时用 shadow 配置重算同一批入口并写入 `asset_entry_shadow_scores`。任务内评估与全局评估走同一双算路径，避免任务重算后 shadow 行陈旧。对比接口输出空分数量、`risk_backed` / `inspection_only` 数量、rescue/lost、basis 变化、档位迁移、平均分差以及 Top K 重叠和最大差值样本。
- 新版本通过 `POST /api/asset-priorities/models` 保存，active 版本不可原地修改；`POST /api/asset-priorities/models/activate` 在同一事务中切换 active/shadow 标记、清空旧配对影子结果并排队全量重算，下一次评估即按新配置执行，无需重启。切换是全局的，没有企业级灰度；回退即重新激活旧版本。
- 升级前的历史基线仍保存在 `asset_entry_score_shadow`，用于对比升级前后；在线双算使用独立的 `asset_entry_shadow_scores`，两组数据互不覆盖。

#### 10.4.6 差异化的证据时效

不再统一 30 天，按来源与字段类型分别定义，例如：直接 HTTP 状态与端口开放 7 天，TLS 指纹与版本 30 天，被动索引 14 天，风险情报 30 天，finding 以活跃状态为准。时效属于画像元数据，读取时算出字段级新鲜度；超过时效只降权、标旧或提高检查价值，不把已有分数静默清零。

验收：在线上同规模数据上，可定位入口数值覆盖率、空分原因只剩 `unobserved`、`risk_backed` 与 `inspection_only` 的档位边界正确、最高分并列比例下降，且人工抽查 Top 20 能逐条说出得分依据。

#### 10.4.7 v4：固定分母、连续分项与可操作检查价值（2026-12-25 落地）

v3 消除了结构性空分，但 2026-12-25 线上只读核对显示它把分数压成了少数几个值：2605 条评分中 **1913 条（73.4%）正好 59 分**，保留 1 位小数只有 13 个不同分值，平均分 56.95，`inspection_only` 的 2356 条全部落在 `normal` 档，没有任何 `low`。根因是动态归一并事后截断：`inspection_only` 只有 `inspection_value` 一个适用分项时，权重合计只有 15，任何正的检查价值都会把结果顶到 59；同时新增一个低评级分项会扩大分母，让已有风险分不升反降。`impact` 标注 0 条、`confidence` 全空、动作日志 0 条，也让置信度与冷却尚未真正参与线上排序（置信度与后台动作日志的补齐见 10.4.8）。

v4 不改入口、字段和双分支语义，只替换计算方式并新增 `bounded_v4` 算法：

1. **固定分母 + 分支 ceiling。** 权重固定为 100 的份额，缺失分项贡献 0 而不退出分母；`risk_backed` 权重 `weakness 60 / exposure 20 / impact 10 / inspection_value 10`、ceiling 100；`inspection_only` 权重 `exposure 20 / impact 15 / inspection_value 65`、ceiling 为 `inspection_only_cap`（默认 59）。这保证了证据单调性：新增任意真实证据只会让分数上升或不变。完整公式与权重表见 4.1。
2. **所有分项改为连续值。** `weakness` 用严重度值表（critical 1.0 / high 0.9 / medium 0.72 / low 0.45 / info 0.2 / 未知 0.3），未验证 finding ×0.85、确认扫描候选 ×0.8、其他候选 ×0.55、外部风险情报按匹配评级 4→0.8 / 3→0.55 / 2→0.35 / 1→0.2，继承信号先降一档；去重后取最强一条，再按最多两条 `value ≥ 0.3` 的独立佐证各 +0.04（封顶 1.0）。`exposure` 由实际最高评级 3 归一（HTTP 2/3、开放服务 1.0），修复 v3 用 `/5` 导致该分项永远只用得到 60% 权重的问题。`impact` 用 `(rating-1)/4`，`1/5` 为中性、`2–5/5` 单调加分。`inspection_value` 改为 0–100 原始分（见 4.2 的因子表）。
3. **检查价值按“可操作的缺口”排序。** 如果直接把“无直接观测 +15、从未检查 +5、缺失比例 55 分”相加，模型会奖励空白本身：没有任何资料、没有任何开放端口的裸 IP 会排在已经确认存活、只缺标题/技术栈/版本的 HTTP 入口之前，与“最可能带来突破的入口”相反。v4 因此按可执行性折算：画像缺口只在有当前直接观测证明该 surface 存在时按 100% 计入，仅有陈旧观测按 75%，完全无观测按 50%；有当前观测但仍缺可由一次低成本检查补齐的字段（状态、标题、技术栈、Server、产品、版本、CPE）额外 +15；有主机名定位符但尚无观测 +5（可直接 HTTP/TLS 探测，无需先扫端口）；保留陈旧证据 15、从未检查 10、登录/管理/控制台/门户命名 10。
4. **冷却作用于检查价值。** 同入口同类别近期 `success_no_new_info` 且之后没有新证据时，`inspection_value` 整体乘以 `0.35`，不再从 5 级评级里硬扣 2 分；HTTP/服务入口的 `selection reason` 同步带出冷却说明。
5. **默认切换一次生效。** schema 幂等写入 v4 配置行，并通过 `asset_priority_schema_flags.model_v4_default` 只执行一次切换：当前 active 为空或仍为 v3 时切到 v4、把 shadow 设为 v3、清空旧的在线影子结果；已有自定义 active 版本时保持不动。`agent.AssetPriorityV3ModelConfig()` 保留 v3 回放配置，`asset-priority-v3` 行继续作为 shadow 使用。部署后 worker 的 `EnqueueAssetPriorityModelBackfill` 会为没有 v4 分数行的外网资产排队重算。

**预演结果。** 将线上库克隆到临时库 `suncrow_preview`，用同一份 v4 代码对 1785 个外网资产的 2605 个入口全量重算（不触碰线上库）：

| 指标 | 线上 v3（同日只读） | v4 预演 |
| --- | ---: | ---: |
| 入口数 / 有数值 | 2605 / 2605 | 2605 / 2605 |
| 正好 59 分 | 1913（73.4%） | 0 |
| 不同分值（1 位小数 / 2 位小数） | 13 / 13 | 92 / 95 |
| 平均分 / 最高分 | 56.95 / 70.00 | 21.63 / 72.50 |
| `≥ 60` 的入口 | 57 | 34 |
| 最大同分组 | 1913（73.4%，同为 59） | 895（34.4%，同为 13.61 的无证据裸 IP） |
| `inspection_only` 档位 | 2356 条全部 `normal` | 2355 `low` + 1 `normal`，0 条 `high/critical` |
| `risk_backed` 档位 | 57 `high` + 192 `normal` | 34 `high` + 214 `normal` + 1 `low` |
| `profile_status` | 无 `current` | 2407 `incomplete` / 198 `stale` / 0 `current` |

分类型预演（分数范围）：

| 入口类型 | basis | 数量 | 平均 | 最低 | 最高 |
| --- | --- | ---: | ---: | ---: | ---: |
| `asset` | `risk_backed` | 125 | 54.21 | 26.10 | 72.20 |
| `web_endpoint` | `risk_backed` | 109 | 46.22 | 37.33 | 65.53 |
| `network_service` | `risk_backed` | 15 | 61.88 | 47.15 | 72.50 |
| `asset` | `inspection_only` | 1660 | 16.59 | 11.31 | 35.19 |
| `web_endpoint` | `inspection_only` | 351 | 22.76 | 10.17 | 34.71 |
| `network_service` | `inspection_only` | 345 | 23.41 | 13.52 | 27.91 |

预演里排序符合预期：最高的是带 1 条未验证 high finding + 1 条佐证证据的 443 服务（`goldengate.grammarly.com`，72.50，`high`）；`inspection_only` 最高的是已有观测、资料缺 60% 的管理入口 `admin.coda.io` 资产级入口（35.19，`normal`），其次是缺标题/技术栈的 `admin.coda.io/healthz` 与 `gateway.superhuman.com/login/api/v1`（34.71，仅比 `normal` 阈值低 0.29）。资料更完整的存活入口回落到约 10–19 分；完全没资料但可定位的裸主机名 15.53、裸 IP 13.61。895 个裸 IP 仍同分，因为它们的证据完全相同；模型不使用资产 ID、随机数或来源数量制造差异。唯一的 `risk_backed` `low` 是 `capi.superhuman.com`（26.10）：只有一条低严重度未验证 finding、没有当前暴露，低于资料缺口极大的管理入口属于预期的跨分支交叠，而不是规则例外。

#### 10.4.8 置信度全覆盖与后台动作日志补齐（2026-12-25）

在 v4 之上补齐了此前“只有部分入口有 `confidence`、后台 runner 不写动作日志”的缺口，评分主分与模型权重不变：

1. **置信度改由已有证据直接计算。** `setPriorityEvidenceConfidence` 不再要求精确入口扫描候选，资产级、HTTP、服务三类可定位入口都生成 `confidence`；不可定位入口保持 `NULL`。因子与 4.4 一致：证据覆盖 35（5 个证据族）、最强来源可靠性 25（定位符 1 至 server-verified finding 5）、证据族独立性 20（不同证据族数量的保守代理，最高 4）、新鲜度 20（`<=24h/5`、`<=7d/4`、`<=14d/3`、`<=30d/2`，否则 1）。`confidence` 不参与 `priority_score`、有效分或档位。
2. **一次性置信度回填。** 新增 `EnqueueAssetPriorityConfidenceBackfill`，通过 `asset_priority_schema_flags.confidence_v2_backfill` 保证只执行一次；服务 worker 启动时与模型回填补齐，把全部外网资产放入 `asset_score_recompute_queue`（reason `confidence_backfill`），旧评分行在后台重算后补上 `confidence`。
3. **原生扫描自动动作日志。** `CompleteScanWorkForNode` 在外部资产平面下收集批内观测，按引擎与候选分类动作类型，事务提交后写入 `asset_entry_action_log`；入口键通过新增的 `db.ResolveAssetPriorityEntryKey` / `ResolveAssetPriorityEntryKeyFromRefs` 解析为已持久化的 `web_endpoint` 或 `network_service`，无精确入口时回退 `asset/self`。日志插入沿用既有触发器，有新事实/候选时自动入队重算。
4. **自动风险验证与 POC 验证动作日志。** `server/asset_priority_backend_actions.go` 提供统一的入口解析与结果映射；只读验证成功时以 observation 作为证据记 `success`，失败、取消、授权阻断分别记 `failed / blocked / rate_limited`；POC 验证按 `confirmed / not_reproduced / inconclusive` 及派发失败记录对应结果并携带 candidate ID。
5. **界面展示。** 资产优先级详情显示 `confidence` 数值，并展开查看 Coverage / Source / Evidence / Freshness 四个因子的评级；未新增多语言 key。

**验证状态。** `agent` 的置信度单元测试（覆盖所有可定位入口、证据强弱与新鲜度单调性、置信度不改变主分）、`db` 的置信度回填与原生扫描动作日志 PG 集成测试、`server` 的风险验证分类与现有风险验证测试、前端 `tsc --noEmit` 与 i18n 校验均通过。线上升级后 `confidence` 的非空覆盖率取决于 worker 回填是否完成；动作日志是否增长取决于部署后是否真实发生扫描或风险验证，未触发时保持为空是数据条件，不是实现缺口。业务影响仍只来自操作员人工标注。

### 10.5 P2：动作结果闭环与校准

P1 的 `inspection_value` 先按已有资料估算；P2 把动作执行结果接进来，让“刚查过、没有新信息”的入口真正降下来，并让新证据立即推动重算。现状是推荐动作只有静态映射，候选只输出 `eligible`，动作执行后不回流；同一入口会被反复推荐刷新，也可能整页候选挤在同一个资产的不同端口。

#### 10.5.1 动作记录

新增入口动作记录（如 `asset_entry_action_log`；若现有任务 action 表已有合适字段则扩展关联），至少包含：动作 ID、`score_id`、资产引用、任务、动作类型、计划与执行时间、结果（`success / success_no_new_info / failed / blocked / rate_limited`）、本次实际覆盖的检查类别（页面内容、技术栈、版本、TLS、服务指纹、认证入口、finding 复核等）、新增证据 ID 与新增事实/候选/finding 数量、耗时与成本。由执行包装统一写入，不依赖模型自报。

#### 10.5.2 结果如何改变排序

- **有新证据：** 立即入队增量重算；对应的资料缺口被补上，`inspection_value` 下降，分数、理由和推荐动作随新证据更新，再进入下一轮候选。
- **成功但无新信息：** 对“该入口 × 该检查类别”写冷却（初始建议：HTTP 刷新 3 天，服务指纹/版本 7 天，页面与技术栈 7 天，全部可配置），降低该入口同类检查的 `inspection_value`。冷却期内同类推荐降权或不输出；其它尚未覆盖的类别（例如做过端口刷新但没查过 TLS）仍可推荐。该入口出现新风险情报、新 finding 或画像变化时，相关冷却立即解除并重新入队。
- **失败或被阻断：** 不算安全结论，也不消耗检查价值。网络类失败按退避允许重试；策略或审批导致的 `blocked` 在授权变化前不重复推荐，并输出原因。
- **已确认 finding：** 复核类动作保持最高优先，不因冷却降权。

#### 10.5.3 多样性与 blocked 候选

- 候选查询加入软上限：同一轮 Top N 中同一父级资产或同一应用默认最多 2 条（同一资产存在已验证高等级 finding 时可放宽），避免刷新、补画像类候选被一个资产的多端口占满。上限可配置，限制放在查询与排序层。
- `blocked` 输出：任务批准 scope 内的入口若因动作策略、目标不匹配或审批状态当前不能执行，返回 `eligibility_status=blocked` 与 `block_reason`，并保留评分。scope 外的入口仍不返回，避免把未授权资产带进上下文。`blocked` 不占可执行候选名次，只作为解释信息展示。

验收：冷却期内同类重复动作比例接近 0；无新信息动作占比相对基线下降；Top 10 的资产与应用分布不再由单点主导；每个 `blocked` 都有机器可读原因；失败动作不产生“已检查安全”的记录；动作结果回流后 `inspection_value` 在重算中体现，而不是只在展示层过滤。

#### 10.5.4 校准

以 10.6 的数据为基础周期性生成评估：哪些规则让入口反复检查却没有新信息，人工 `false_positive / defer` 是否集中，当前有多少入口仍缺资料，阻断是否主要来自 scope/审批而不是评分。实现落点为：

- `GET /api/asset-priorities/calibration` 返回动作结果分布、无新信息率、重复无新信息动作数、阻断率、决策与反馈分布、当前 active 模型各 basis 的入口数，并附带 `assessment` 结构化建议与最近 `runs` 快照。
- `BuildAssetPriorityCalibrationAssessment` 规则：无新信息率高或 7 天内重复无新信息动作多时，建议按 1.5 倍且至少增加 24 小时延长 HTTP/服务/画像冷却；`false_positive` 在已结算反馈中占比高时建议将 `inspection_only_cap` 下调 5（不低于 30）；阻断率高时建议检查 scope 与审批策略，不改评分配置；大量入口 `insufficient_data` 时建议先补采集覆盖；`assessment` 同时给出可直接提交的新版本 ID 与完整 `suggested_config`。
- 服务 worker 在启动后及之后每 6 小时检查一次，若最近 7 天没有记录则写入一条 `asset_priority_calibration_runs` 快照；数据库写入条件保证重复调用不会刷出多条。
- 校准不自动改分、不自动切换模型。操作员审阅建议与 shadow 对比后，用 `POST /api/asset-priorities/models` 保存建议版本，再调用 `activate` 发布；人工反馈继续只影响有效分排序和校准输入，不回写原始评分。

### 10.6 指标与上线门槛

#### 10.6.1 指标口径

| 指标 | 定义 | 用途 |
| --- | --- | --- |
| Top K 采纳率 | 注入区块或候选队列 Top K 中被 `selected` 的入口占比 | 检验排序是否贴近实际决策 |
| 有效发现率 | 选定入口后 N 天内产生新 finding、关键新事实或补全关键指纹的比例 | 检验选得准不准 |
| 单位有效发现成本 | 产生一次有效发现所需的动作数与耗时 | 检验是否更省力 |
| 数值覆盖率 | 可定位外网入口中有数值 `priority_score` 的比例，按入口类型和 `score_basis` 分列 | 检验当前模型是否消除结构性空分 |
| 空分原因分布 | `insufficient_data` 的入口数及原因，只应为无法定位或无法形成检查价值 | 防止空分换名字继续存在 |
| 依据与档位分布 | `risk_backed / inspection_only` 在 `critical / high / normal / low` 各档的入口数 | 检验 `inspection_only` 不越级到高风险档 |
| 区分度 | 不同分数值的数量、最大同分组占比、Top N 截断线同分数量 | 检验是否又退化成两三个分数值 |
| 证据单调性 | 新增一条真实证据后同入口分数下降的样本数（应为 0） | 检验固定分母是否被改回动态归一 |
| 检查价值排序合理性 | `inspection_only` 中“已观测且缺低成本字段”的入口应高于“完全无证据的裸资产”；最高分 `inspection_only` 应是有观测或高价值命名的入口 | 检验检查价值是否又奖励空白 |
| 人工可信度抽查 | Top 20 中每条能由分项与证据解释、无明显荒谬入选的比例 | 补充纯统计看不到的语义错误 |
| 重复动作率 | 冷却期内同一入口同一类别再次执行的比例 | 检验 P2 冷却 |
| 无新信息动作占比 | 结果为 `success_no_new_info` 的动作占比 | 检验是否在做无用功 |
| 高分无结论占比 | 如 ≥60 分且 30 天内无动作、无结论的入口占比 | 检验优先级是否真被消费 |
| 漏判案例 | 低分或空分入口后续产生有效发现的案例数与特征 | 校准权重与门槛 |
| 重算覆盖率与延迟 | 变脏入口在阈值时间内完成重算的比例与 P95 延迟 | 检验 P0 自动重算 |
| `stale` 滞留时长 | 入口处于待更新状态的时间 P50/P95 | 检验数据新鲜度 |
| 人工反馈分布 | `key / false_positive / defer` 的占比与集中特征 | 检验误判并作为校准输入 |

所有比例按 `score_basis` 及档位分开统计，不用总体平均掩盖空分或把 `inspection_only` 混入风险指标；只统计真实动作和真实证据变化，重算本身不算发现。空分只指 `insufficient_data`，不再把“没有弱点证据”统计为空分。

#### 10.6.2 上线门槛（建议值，回放后定稿）

- **P0：** 证据变化后自动重算入队覆盖率 100%；单入口重算 P95 ≤ 5 分钟；HTTP 入口字段齐全时完整度可达 100% 且实际出现 `current`；写反馈后五处消费面顺序一致；Planner 注入后新目标选择的决策记录率 ≥ 95%。
- **P1（v4 预演基线，2026-12-25）：** 可定位入口数值覆盖率 100%，`insufficient_data` 只剩无法定位的异常记录；当前有弱点证据的入口全部保持 `risk_backed`；`inspection_only` 全部 ≤ `inspection_only_cap`（默认 59）且不出现 `high/critical`；正好等于上限的入口从 1913（73.4%）降到 0；1 位小数不同分值从 13 升到 92；最大同分组从 90.4% 降到 34.4%，且剩余同分只出现在证据完全相同的裸 IP 上；`risk_backed` 保持在 `normal/high`（个别只有弱证据且无当前暴露的入口落到 `low`，需在抽查中确认可解释）；Top 20 逐条可解释；上线后仍需用真实动作数据验证有效发现率与 Top 20 命中率相对 v3 不下降。
- **P2：** 冷却期内同类重复动作率 < 1%；无新信息动作占比相对基线下降 ≥ 30%；Top 10 满足多样性上限；`blocked` 均带原因；经过至少一个观察周期后，接入动作结果的版本在有效发现率上不低于未接动作结果的版本。

达不到门槛的项保留开关，不进入默认流程。

### 10.7 实施顺序与落点

| 阶段 | 工作项 | 主要落点 | 依赖 |
| --- | --- | --- | --- |
| P0 | Planner 每轮注入候选区块 | `agent/planner.go` 每轮上下文组装；`agent/asset_priority.go` 候选区块构建；工具说明同步更新 | 无 |
| P0 | 自动增量重算队列与 worker | 新迁移建队列表；`agent/asset_priority.go` 抽出上下文无关的评估入口；`server/` 新增 ticker 调度器；失效触发器补入队 | 无 |
| P0 | HTTP 画像补齐与字段来源 | `agent/asset_priority.go` 画像构建；HTTP 观测相关表按需加列；画像版本升 v2 | 无 |
| P0 | 有效分统一口径 | `db/asset_priority.go`、`db/asset_list_filter.go`、`db/asset_priority_top.go`、`db/asset_priority_feedback.go`、`agent/asset_priority.go` | 无 |
| P1 | v3 检查价值、`score_basis`、两分支门槛 | 新迁移给评分表加 `score_basis` 等字段；`agent/asset_priority.go` 评分与解释；规则配置；评分测试覆盖两分支与上限 | P0 画像 v2 |
| P1 | 入口级证据传导 | `agent/asset_priority.go` 评分；`db/asset_priority.go` finding/风险情报装载与入口匹配 | 无 |
| P1 | 影子评分、版本切换与前端解释（已落地） | `db/asset_priority_schema.go` 建 `asset_priority_model_configs` 与 `asset_entry_shadow_scores`；`agent/asset_priority_config.go` 配置加载与校验；`agent/asset_priority.go` 双算；`server/asset_priority_api.go` 版本与对比接口；前端展示 `score_basis` | P1 前两项 |
| P1.5 | v4 固定分母、连续分项与可操作检查价值（已落地） | `agent/asset_priority.go` 的 `bounded_v4` 分支、连续 `inspection_value`、弱点证据强度与佐证；`agent/asset_priority_config.go` 的 v4 默认与 v3 回放配置；`db/asset_priority_schema.go` 的 v4 配置行与 `asset_priority_schema_flags` 一次性切换；前端连续分数显示 | P1、P2 动作冷却 |
| P2 | 动作结果记录与冷却（已落地） | `db/asset_priority_actions.go`；`agent/asset_priority_action_log.go` 执行层自动写入；`agent/asset_priority.go` 检查价值、冷却、候选排序与推荐动作 | P0 自动重算、P1 `inspection_value` |
| P2 | 多样性与 `blocked` 候选 | `db/asset_priority.go` 候选查询；`agent/asset_priority.go` | 无 |
| P2 | 权重与门槛校准（建议闭环已落地） | `db/asset_priority_models.go` 指标与快照；`agent/asset_priority_calibration.go` 建议生成；`server/asset_priority_worker.go` 周期快照；模型版本发布与切换接口 | P1、P2 数据积累 |

内网与云入口沿用同一框架另行接入：复用入口、画像、反馈与动作闭环，画像字段、证据来源和风险规则分别定义，不直接套用外网 Web 权重；接入前提是归属、授权 scope 与审计路径都已具备。优先级本身仍不改变内网资产必须绑定公司的硬约束。

## 11. 代码落点

- 评分、画像、证据传导、检查价值、推荐动作、Planner 注入：`agent/asset_priority.go`（v4 入口为 `recalculatePriorityCandidateBoundedV4`、`applyPriorityInspectionValueBoundedV4`、`priorityWeaknessFromEvidence`、`severityValue`、`priorityRiskRatingValue`）；模型默认与回放配置：`agent/asset_priority_config.go`；Planner situational 上下文追加点：`agent/planner.go`。
- 评分表与 upsert、finding proof 持久化、解释/历史/候选查询、统一有效分 SQL：`db/asset_priority.go`、`db/asset_priority_effective.go`。有效分与档位的唯一 Go 入口是 `agent.priorityEffectiveScoreWithConfig` / `AssetPriorityModelConfig.band`（读取活动配置）；SQL 读取 `asset_priority_active_config()`，两者口径一致。
- 有效分列表聚合、排序、筛选与分布：`db/asset_list_filter.go`、`db/assets.go`、`db/asset_priority_bands.go`。
- 幂等 schema 与触发器：`db/asset_priority_schema.go`（由 `db/db.go` 在迁移后持锁执行；含 v2/v3/v4 配置行、`asset_priority_schema_flags` 与一次性 `model_v4_default` 切换）；无独立编号迁移，避免与工作区未合并迁移冲突。
- 持久化重算队列与模型回填：`db/asset_priority_queue.go`；服务 worker：`server/asset_priority_worker.go`，在 `server/server.go` 注册 `asset-priority-recompute` singleton。
- 动作记录与读取：`db/asset_priority_actions.go`；HTTP API：`server/asset_priority_api.go`，路由注册和权限在 `server/server.go`。
- 工具执行层自动动作日志：`agent/asset_priority_action_log.go`，在 `agent/assembly.go` 的工具包装链中接入；目标解析与证据水位：`db/asset_priority_action_targets.go`。
- 后台自动动作日志：原生扫描 `db/scan_results.go` + `db/scan_priority_actions.go`；自动风险验证 `server/risk_verification.go`；POC 验证 `server/risk_validation.go`；统一入口解析与结果映射 `server/asset_priority_backend_actions.go`、`db/asset_priority_entry_keys.go`。
- 模型配置、影子双算与切换：`db/asset_priority_models.go`、`agent/asset_priority_config.go`、`agent/asset_priority.go`；切换排队：`db/asset_priority_queue.go` 的 `EnqueueAllAssetPriorityRecompute`。
- 周期校准：`agent/asset_priority_calibration.go`、`db/asset_priority_models.go`、`server/asset_priority_worker.go`、`server/asset_priority_api.go`。
- 公司 Top 资产有效分：`server/company_risk_assets.go`。
- 前端类型与资产/公司详情：`web/src/lib/types.ts`、`web/src/app/(main)/function/assets/_components/asset-priority-detail.tsx`、`web/src/app/(main)/function/companies/detail/_components/company-risk-assets.tsx`。
- 专项测试：`agent/asset_priority_test.go`、`agent/asset_priority_global_test.go`、`agent/asset_priority_action_log_pg_test.go`、`agent/asset_priority_model_pg_test.go`、`agent/asset_priority_calibration_test.go`、`db/asset_priority_v3_pg_test.go`、`db/asset_priority_feedback_pg_test.go`、`db/asset_list_priority_filter_test.go`、`db/scan_priority_actions_pg_test.go`、`server/asset_priority_backend_actions_test.go`、`server/asset_priority_model_api_test.go`。
- 早期表结构迁移：`db/migrations/0119_asset_entry_priority.sql`、`0120`、`0121`、`0122`、`0123`、`0153`；内网公司归属硬约束：`db/migrations/0124_intranet_asset_company_binding.sql`。

### 11.1 上线后仍需补齐

- **无证据裸资产仍会成组同分。** v4 预演里 895 个裸 IP 同为 13.61 分、226 个同为 13.69 分。它们没有任何可用于排序的差异证据；下一步应让采集先产生端口/HTTP/技术栈观测，而不是用资产 ID、随机数或来源数量制造区分度。
- **`inspection_value` 的因子结构不在配置表内。** 权重、上限、档位、时效、冷却可经模型版本调整，但 60/15/15/10/10/5 的因子上限和“可操作缺口”规则需要发新版算法代码；若后续校准发现需要频繁调这些值，应把因子权重迁入 `asset_priority_model_configs` 并做版本化回放。
- **置信度来源独立性仍是代理。** 所有可定位入口都已计算 `confidence`，但 `source_independence` 仍以不同证据族数量近似，完整来源谱系尚未持久化，因此最高只到 4/5；待补充来源/采集实例谱系后再考虑放宽上限。
- **业务影响仍依赖人工标注。** `asset_entry_business_impact` 没有自动生成逻辑，操作员未标注的入口 `impact` 保持缺失并按 0 贡献；线上分布需要通过标注逐步积累。
- **动作日志依赖真实后台执行。** 执行层工具包装、原生扫描、自动风险验证与 POC 验证均已接入写入，但只有部署后实际发生扫描或风险验证时才会产生记录；没有新事件时 `asset_entry_action_log` 保持为空不代表功能缺失。`success_no_new_info` 的 0.35 冷却与 `blocked` 原因仍需在真实任务运行后观察分布与效果。
- **`exposure` 的观测层级有限。** 目前只有 HTTP 状态（2）与开放服务（3）两档；若未来能可靠识别认证入口、暴露在公网的管理面或已验证的可利用暴露面，可作为新模型版本扩展该标尺。
- 为 `assets` 旧画像字段补充逐字段来源时间；当前只能提供来源级新鲜度。
- 内网与云入口尚未接入同一套评分：复用入口、画像、反馈、动作闭环与模型配置框架，但需分别定义画像字段、证据来源、风险规则与权重；内网资产绑定公司的硬约束不变。
- 模型切换目前是全局单一 active/shadow 对，没有按企业灰度或 A/B 分流；如后续需要，可在评估入口按企业做版本路由。
- 校准建议基于规则阈值，尚未做历史回放式自动权重搜索；它输出可审阅的配置版本与指标依据，发布仍由操作员确认。

