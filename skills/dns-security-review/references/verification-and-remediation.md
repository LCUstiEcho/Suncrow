# DNS 与域名安全：导出、证据、修复与回归（verification and remediation）

本文件给出离线姿态导出的最小字段、证据分级、优先级口径、根因修复模式与回归 / 报告模板。
脚本只解析本地导出；不发送 DNS 查询、不尝试区域传送、不修改记录。

## 1. 只读材料与最小化

- **注册商导出**：域名状态列表（`clientTransferProhibited` 等）、到期时间、自动续费、联系人与锁状态截图。
- **DNS 提供商 / 区域导出**：区域文件、DNSSEC 配置与 DS / DNSKEY 摘要、NS 列表与网络 / 提供商信息、
  AXFR / IXFR / NOTIFY 策略、动态更新策略、CAA、通配符与委派子域清单。
- **解析器导出**：`allow-recursion` / `allow-query`、`dnssec-validation`、RRL / 限速、查询日志开关、
  QNAME minimization、forwarders 列表。
- **脱敏**：不写 TSIG / GSS-TSIG 密钥、API 令牌、DNSSEC 私钥、内部主机名与内网地址原文；必要时用稳定
  别名替换。证据记录 `来源 + 字段 + 值或摘要 + UTC 时间`。
- **核对公开记录**：仅在授权范围内用标准解析器做少量只读查询（如 `dig +short`、`dig DS`、
  `dig DNSKEY`、`dig CAA`），记录解析器、TTL 与时间；不循环爆破、不发起 AXFR / IXFR。

## 2. 离线 JSON 的最小字段

脚本接受单个对象、对象列表、`{"zones": [...]}` / `{"domains": [...]}` / `{"instances": [...]}`，或
每行一个对象的 JSONL。字段名大小写不敏感，支持蛇形 / 连字符写法。

区域 / 域名记录（最小示例）：

```json
{
  "domain": "example.com",
  "zone_signed": true,
  "ds_in_parent": true,
  "dnssec_algorithm": "ECDSAP256SHA256",
  "nsec3_iterations": 0,
  "zone_transfer": "acl",
  "dynamic_update": "secure",
  "ns_count": 3,
  "ns_networks": 3,
  "ns_providers": 3,
  "caa_present": true,
  "dangling_records": 0,
  "lame_delegation": false,
  "wildcard": false,
  "internal_leak": false,
  "registrar_lock": true,
  "expiry_days": 180
}
```

递归解析器记录（用 `role: resolver` 区分）：

```json
{
  "role": "resolver",
  "name": "resolver-1.internal",
  "recursion": "acl",
  "dnssec_validation": true,
  "rate_limit": true,
  "query_logging": true,
  "qname_minimization": true
}
```

取值约定：

- `zone_transfer` / `recursion`：`open` / `any` 表示对任意来源开放；`acl` / `restricted` / `closed` /
  `disabled` 表示受限。也接受布尔 `axfr_open` / `open_recursion`。
- `dynamic_update`：`secure` / `tsig` / `gss-tsig` 或 `none` / `disabled` 为安全；
  `insecure` / `nonsecure` / `nonsecure-and-secure` / `open` 为不安全。布尔 `true` 需同时给出
  `tsig` / `gss_tsig` 为真才算安全。
- `ds_in_parent` / `caa_present` 接受布尔、非空列表或记录文本；`registrar_lock` 也接受
  `registrar.statuses` 列表（含 `clientTransferProhibited` 或 `registrylock` 为已锁）。
- `expiry_days` 为距到期的整数天数；`dangling_records` / `wildcard` / `internal_leak` /
  `lame_delegation` 接受布尔、计数或列表。
- 缺失字段写 `UNKNOWN` / 省略均可；脚本会输出 `DNS-INCOMPLETE-POSTURE`（info）列出缺失核心字段，
  而不是把它当成通过。

## 3. 证据分级

| 级别 | 含义 | 例子 |
|:---|:---|:---|
| 已确认 | 导出字段或管理面明确显示 | `zone_transfer: "any"`（提供商导出，UTC 时间） |
| 导出推断 | 由导出结构或汇总推断 | `ns_providers: 1` 推断单提供商集中 |
| 假设（待验证） | 需要人工 / 管理面确认 | 记录看起来无人使用，可能悬空 |
| UNVERIFIED | 字段缺失或无法核对 | 导出没有 `ds_in_parent` 字段 |

不编造 NS 数量、算法、签名有效期、DS 或注册商状态；引用托管商默认行为时注明官方文档版本与日期。

## 4. 优先级矩阵

| 优先级 | 典型条件 | 例子（规则 id） |
|:---|:---|:---|
| P0 / high | 直接导致劫持、欺骗或信息泄露 | 开放递归（`DNS-PUBLIC-RECURSION`）、开放区域传送（`DNS-ZONE-TRANSFER-OPEN`）、不安全动态更新（`DNS-DYNAMIC-UPDATE-INSECURE`）、悬空记录（`DNS-DANGLING-RECORD`）、DNSSEC 断链（`DNS-DNSSEC-DS-MISSING` / `DNS-DNSSEC-DS-ORPHAN`）、单 NS（`DNS-NS-SINGLE`）、7 天内到期（`DNS-DOMAIN-EXPIRY-SOON`） |
| P1 / medium | 重要控制缺失或链不完整 | DNSSEC 未签名（`DNS-DNSSEC-UNSIGNED`）、弱算法（`DNS-DNSSEC-WEAK-ALGORITHM`）、解析器不验证（`DNS-DNSSEC-NO-VALIDATION`）、lame delegation、内部暴露、注册商锁关闭、30 天内到期 |
| P2 / low | 加固与卫生 | CAA 缺失、通配符、NS 集中、RRL / 查询日志 / QNAME minimization 关闭、NSEC3 iterations 过高 |
| info | 证据缺口 | `DNS-INCOMPLETE-POSTURE` |

实际定级需结合域名业务重要性、暴露面、补偿控制与利用前置条件；最终以授权方确认与 `vuln-triage` 为准。

## 5. 根因修复模式

### 5.1 委派与注册商

- 根因：注册商 / 注册局锁未启用、到期与续费无告警、子域委派未登记。
- 修复：启用转移锁（必要时注册局锁）、开启自动续费与 30 / 7 天告警、注册商账户 MFA 与最小权限；
  建立子域委派台账与回收流程；清理指向已停用提供商的 NS 委派与过期 glue。
- 回归：重新导出注册商状态与父区 NS / DS；确认锁状态与委派集合符合台账。

### 5.2 权威 DNS、区域传送与动态更新

- 根因：`allow-transfer { any; }`、NOTIFY 无限制、动态更新未强制 TSIG 或 AD 集成区使用
  `Nonsecure and secure`、NS 单点或集中在同一网络。
- 修复：AXFR / IXFR 仅允许受信任 secondary 源地址并叠加 TSIG；启用隐藏主与内网管理面；
  动态更新改为仅 TSIG / GSS-TSIG；AD 集成区改为 `Secure only`；NS 至少 2 个并跨网络 / 提供商。
- 回归：用导出核对策略；在授权测试环境中用 secondary 验证传送仍可用、其他来源被拒绝；不要对生产
  服务器做未授权的传送验证。

### 5.3 DNSSEC 链

- 根因：签名后未把 DS 交给父区；DS 与 DNSKEY 不匹配；算法过时；轮换未按流程；未签名。
- 修复：先在父区发布 / 确认 DS，再签名或切换算法；采用预发布 / 双签名的 KSK 轮换；用当前建议算法；
  密钥放 HSM / KMS 或离线保护；监控签名有效期与链状态；在递归侧启用验证。
- 回归：读取 DS / DNSKEY 摘要与签名有效期（只读查询或导出）；在验证型解析器上确认链有效。

### 5.4 递归解析器

- 根因：递归 ACL 过宽（`any`）、默认配置对公网开放、未启用 DNSSEC 验证、无限速与日志。
- 修复：`allow-recursion` / `allow-query` 仅限内部网段；公网侧关闭递归或前置受控转发；开启
  DNSSEC 验证、RRL / 限速、查询日志与 QNAME minimization；限制转发器并审计其信任边界。
- 回归：从授权外部探针确认不再开放递归（仅限授权范围）；导出核对 ACL、验证与限速开关。

### 5.5 记录卫生与接管面

- 根因：云资源释放后 DNS 记录未清理、SaaS 自定义域释放后验证记录残留、子域委派无人认领、通配符放大。
- 修复：删除悬空 CNAME / A / AAAA / NS；建立资源释放与 DNS 清理的联动检查；限制通配符并监控新增
  目标；清理公共区内部主机名 / 私有地址 / 验证令牌；建立过期记录巡检。
- 回归：重导出记录清单确认悬空候选为 0；对已清理域名确认无解析目标可被重新注册或认领（只读核对）。

## 6. 回归与复核

1. 重新导出注册商 / DNS 提供商 / 解析器姿态，运行脚本对比修复前后的规则命中：

```bash
python skills/dns-security-review/scripts/check_dns_posture.py --input after-fix.json --json --fail-on high
```

2. 对公开记录做少量只读查询确认变更生效（TTL 过期后）：如 `dig +short NS`、`dig DS`、
   `dig DNSKEY`、`dig CAA`；记录解析器、TTL 与时间。
3. 不把脚本 `0 条候选` 当作修复完成：需要确认 `DNS-INCOMPLETE-POSTURE` 不再提示缺失字段，且管理面
   导出反映目标配置。
4. 记录复核日期、复核人、证据与残余风险。

## 7. 报告最小结构

- 范围与授权（域名 / 区域 / 解析器、视图、时间）
- 资产清单与证据来源
- 姿态矩阵（逐项：现状 / 证据 / 判定 / 规则 id）
- 风险与优先级（含未确认项）
- 根因修复建议与回归步骤
- 未覆盖 / 未导出 / 需动态验证的事项
- 复核记录
