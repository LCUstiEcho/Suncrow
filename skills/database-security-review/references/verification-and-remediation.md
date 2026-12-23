# 数据库安全：导出、证据、修复与回归（verification and remediation）

配合 [`../SKILL.md`](../SKILL.md) 与 [`database-review-checklist.md`](database-review-checklist.md) 使用。
全部流程以**本地只读导出**为输入：不连接数据库、不验证口令、不执行查询、不读取业务数据。

## 1. 只读材料与最小化

- 使用云控制台 / 管理 API 的配置导出、DBA 提供的只读设置快照、权限审计报告或离线姿态 JSON；
  不让导出包含口令、连接串、私钥、完整查询文本或个人数据。
- 实例名、账号名、主机名在报告中可按需替换为稳定别名；保留“同一对象在不同证据中的对应关系”。
- 每份材料记录：来源系统、导出人 / 自动化、采集时间（UTC）、范围（库 / 集群 / 账号）、解析器或
  工具版本、原始文件名或证据 ID。
- 只读导出不等于可以跳过授权；对生产导出仍需批准、最小范围与留存期限。

## 2. 离线 JSON 的最小字段

脚本接受单个对象、对象列表或 `{"records":[...]}`。不同引擎字段可裁剪，但核心字段缺失会得到
`DB-INCOMPLETE-POSTURE`（info），而不是“安全”。

```json
{
  "engine": "postgresql",
  "settings": {"password_encryption": "scram-sha-256"},
  "network": {"listen_addresses": ["10.0.0.5"]},
  "exposure": {"public": false},
  "tls": {"enabled": true},
  "auth": ["scram-sha-256"],
  "accounts": [
    {"name": "app_rw", "login": true, "superuser": false, "shared": false}
  ],
  "roles": [
    {"name": "app_readwrite", "createdb": false, "createrole": false,
     "bypassrls": false, "replication": false, "admin_option": false}
  ],
  "databases": [
    {"name": "app", "multi_tenant": false, "rls_enabled": true,
     "public_schema_create": false}
  ],
  "backup": {"enabled": true, "encrypted": true, "restore_tested": true},
  "audit": {"enabled": true},
  "extensions": ["pg_stat_statements"],
  "replication": {"enabled": true, "tls": true, "uses_superuser": false}
}
```

字段值是“导出的姿态”，不是凭据；不要为了填满 JSON 而自行推断或生成口令。

## 3. 证据分级

| 状态 | 含义 | 示例 |
|:---|:---|:---|
| `已确认（证据: …）` | 导出 / 控制台字段明确显示 | `tls.enabled=false` 且有导出时间 |
| `假设（待验证）` | 基于命名、架构或默认值的推断 | 账号名像应用账号，但用途未确认 |
| `UNVERIFIED` | 关键字段未导出或无法确认 | 导出中没有 `audit` 或 `rls_enabled` |
| `UNABLE TO CITE` | 想写结论但找不到来源 | 不能把口头说明写成已验证 |

不要把“没有候选”写成“没有风险”；没有导出字段时写缺失项和下一步取证方式。

## 4. 优先级矩阵

| 观察 | 直接风险 | 建议优先级 | 备注 |
|:---|:---|:---|:---|
| 公网 + 免认证 / trust / `allow` | 未授权访问数据面 | 高 | 先确认网络路径和认证导出，再立即限制来源 |
| 应用账号 superuser / `db_owner` / `all privileges` | 凭据泄露放大为整库控制 | 高 | 结合数据分级与补偿控制，但不要只写“加固” |
| 多租户缺 RLS / 等价隔离 | 跨租户读写 | 高 | 需核对应用层是否另有隔离证明 |
| TLS 关闭且跨不可信网络 | 连接与凭据暴露 | 高 / 中 | 内网隔离不能自动等于安全 |
| 备份未加密 / 无恢复演练 | 副本泄露或不可恢复 | 中 | 结合备份访问权限、保留时间与加密密钥管理 |
| 审计关闭 / 日志无保留 | 检测与追溯缺失 | 中 | 与管理面审计、云审计盲区一起评估 |
| 特权扩展 / 复制 superuser | 权限边界扩大 | 中 | 先确认业务必要性，再改最小权限与 TLS |
| 共享账号 / 过期角色 | 归因和卫生问题 | 低 / 中 | 有审计补偿时可降级但不能省略 |

## 5. 根因修复模式

### 5.1 暴露与传输

1. 先将数据库移出公网或撤销不必要的来源；管理面走堡垒机 / PAM，应用使用私有网络。
2. 监听地址绑定到所需内网接口；同步检查 IPv6、临时安全组、代理与只读副本。
3. 强制 TLS；把 `prefer` / `optional` 明确迁移为 required，配置可信证书并验证客户端 / 服务端身份。

### 5.2 认证与账号

1. 移除 `trust` / `allow` / `none` 与无计划的 legacy hash；迁移到引擎当前推荐的认证方式。
2. 应用、迁移、备份、复制、监控拆分账号；每个账号有用途、所有者、来源限制和轮换策略。
3. 人类管理访问通过 PAM / 堡垒机短时提权并会话审计；不共享长期管理员口令。

### 5.3 权限与隔离

1. 撤销应用 / 服务账号的 superuser、`db_owner`、`all privileges` 与不必要管理角色。
2. 检查 PUBLIC 继承、schema / 表 / 列权限、视图与函数的高权限执行；按最小权限重新授权。
3. 多租户库启用 RLS / 等价隔离并写跨租户回归测试；PUBLIC schema 创建权收回迁移角色。

### 5.4 备份、审计与扩展

1. 备份启用加密、限制恢复 / 删除权限，定期在隔离环境做恢复演练并记录校验结果。
2. 打开认证失败、权限变更、敏感对象访问与管理面审计；集中日志、防篡改、保留与告警。
3. 清理未使用扩展；特权扩展必须有 owner、版本、业务理由和最小权限方案。复制使用专用账号并强制 TLS。

## 6. 回归与复核

- 修复后重新导出同一组字段，保留前后快照；按导出时间与引擎版本对比，不只写“已修复”。
- 回归项至少包含：暴露 / 来源、TLS、认证方式、账号特权、RLS / PUBLIC、备份加密 / 恢复、
  审计日志、扩展 / 复制。
- 变更窗口、迁移期临时放宽、补偿控制和复核负责人写入报告；未复核项写 `UNVERIFIED`。
- 报告中只放必要的脱敏字段；不要把连接串、口令、私钥、完整审计日志或业务数据附在发现里。

## 7. 报告最小结构

1. 范围与授权（实例、环境、时间）
2. 姿态矩阵（暴露 / TLS / 认证 / 权限 / 隔离 / 备份 / 审计 / 扩展 / 复制）
3. 已确认候选与证据（含脱敏原始值）
4. 未验证项与缺失字段
5. 优先级、影响、根因与修复
6. 回归方式与复核时间
