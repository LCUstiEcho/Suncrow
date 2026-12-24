# 容器运行时：验证、定级与修复

本文件只描述**只读证据采集、离线核对与根因修复**；不包含特权容器逃逸、socket 挂载利用、
设备滥用、capability 提权或宿主机修改步骤。动态验证只在明确授权且隔离的主机上进行。

## 1. 只读材料

- daemon 配置只读视图（如 `daemon.json` 的属性导出）、daemon 版本与监听方式。
- 容器 inspect 导出（`privileged`、`user`、`cap_drop` / `cap_add`、`security_opt`、mounts、
  devices、namespace 模式、资源上限、镜像引用）。
- 镜像清单 / 签名与扫描状态导出（签名验证、digest、扫描结果）。
- 主机侧：runtime socket group 成员、auditd 状态、rootless / userns 配置。
- 记录来源、宿主机、runtime 版本、环境、导出时间（UTC）；**不要**导出容器环境变量中的凭据、
  镜像层内容或业务数据。

## 2. 最小 JSON 姿态导出

```json
{
  "host": "docker-prod-01",
  "runtime": "docker",
  "environment": "production",
  "daemon": {
    "remote_api_exposed": false,
    "tls_remote_api": true,
    "insecure_registries": [],
    "userns_remap": true,
    "icc": false,
    "seccomp_default": true,
    "apparmor_default": true,
    "live_restore": true,
    "authorization_plugin": true,
    "rootless": true,
    "auditd_enabled": true,
    "docker_socket_group_members": []
  },
  "containers": [
    {
      "name": "api",
      "privileged": false,
      "user": "1000",
      "read_only_rootfs": true,
      "cap_drop": ["ALL"],
      "cap_add": [],
      "no_new_privileges": true,
      "seccomp": "runtime/default",
      "apparmor": "docker-default",
      "mounts_docker_socket": false,
      "host_path_mounts": [],
      "devices": [],
      "host_network": false,
      "host_pid": false,
      "host_ipc": false,
      "memory_limit_mb": 512,
      "cpu_limit": 1.0,
      "image_tag": "1.4.2",
      "image_digest_pinned": true,
      "signed": true,
      "scan_status": "passed"
    }
  ],
  "images": [
    {"name": "api:1.4.2", "digest_pinned": true, "signed": true, "scan_status": "passed"}
  ]
}
```

- 只导出控制布尔值、能力名、挂载路径别名与阈值；**不要**导出凭据、环境变量值或镜像层内容。
- 每个字段必须来自可核对的导出；不知道就写 `unknown`，脚本会报 `CTR-INCOMPLETE-POSTURE`。
- 多主机可导出为 JSON 数组、`{"hosts": [...]}` 包装或 JSONL 每行一条记录。

## 3. 证据与不确定度

| 状态 | 用法 |
|:---|:---|
| `已确认（证据: …）` | 导出字段直接支持，例如 `containers[0].privileged=true`（`runtime.json:containers[0].privileged`） |
| `假设（待验证）` | 由默认值、编排器配置或基线推断，尚未拿到导出 |
| `UNVERIFIED` | 导出没有该字段，且无文档 / 配置可核对 |
| `UNABLE TO CITE` | 无法取得任何可引用来源；不得写成结论 |

规则输出是启发式候选：daemon 默认值、编排器注入的安全上下文与主机级 LSM 可能未出现在导出
中；`user` 缺失在 Docker 默认下等于 root，但 Kubernetes 的 `runAsNonRoot` 可能已覆盖。
不要编造 daemon 配置、容器参数或扫描结果。

## 4. 规则与定级口径

| 主题 | 规则 | 默认级别 |
|:---|:---|:---|
| privileged、runtime socket 挂载、host PID、危险 capability | `CTR-PRIVILEGED-CONTAINER`、`CTR-DOCKER-SOCKET-MOUNTED`、`CTR-HOST-PID`、`CTR-DANGEROUS-CAP-ADDED` | high |
| daemon 远程 API / 不安全 registry | `CTR-DAEMON-REMOTE-API-EXPOSED`、`CTR-DAEMON-INSECURE-REGISTRY` | high |
| host network / IPC、root 用户、未 drop ALL、seccomp 关闭、hostPath、设备暴露、未签名 / 未扫描、socket group、默认 seccomp | 对应 `CTR-*` 规则 | medium |
| 可写根文件系统、no-new-privileges、AppArmor、内存 / CPU 上限、latest / digest、userns、icc、授权插件、auditd | 对应 `CTR-*` 规则 | low |
| rootless、live-restore | `CTR-DAEMON-ROOTLESS-OFF`、`CTR-DAEMON-LIVE-RESTORE-OFF` | info |
| 核心字段缺失 | `CTR-INCOMPLETE-POSTURE` | info |

## 5. 优先级矩阵

| 优先级 | 典型组合 |
|:---|:---|
| P0 | privileged 容器；挂载 docker.sock；host PID + 高权限；daemon 远程 API 无 TLS |
| P1 | 危险 capability；不安全 registry；seccomp 关闭；宿主机 socket group 含普通用户 |
| P2 | host network / IPC、root 用户、可写根文件系统、hostPath / 设备暴露、未签名 / 未扫描镜像、无资源上限 |
| P3 | AppArmor、no-new-privileges、latest / digest、userns、icc、授权插件、auditd、rootless、live-restore |

## 6. 根因修复模式

- **去特权**：禁止 `--privileged`；用精确 capability、device 与 seccomp / AppArmor 配置替代。
- **去 socket 挂载**：不向业务容器挂载 runtime socket；需要管理能力时使用受限代理 / API 或
  单独的控制面容器。
- **namespace 隔离**：不共享 host PID / network / IPC；确需时限定到单独的安全域并审批。
- **非 root 与只读根**：镜像内创建非 root 用户、`user: "1000"`、`read_only_rootfs: true`，
  可写路径限制到卷 / tmpfs。
- **能力最小化**：`cap_drop: ["ALL"]`，只按需添加非危险 capability；`no-new-privileges`、
  seccomp runtime/default、AppArmor docker-default。
- **Daemon 基线**：不暴露远程 API，必须暴露时强制 TLS 客户端认证；清理 `insecure-registries`；
  启用授权插件、userns remap / rootless、默认 seccomp、auditd；最小化 socket group。
- **资源与供应链**：内存 / CPU / PID 上限、日志轮转；按 digest 固定镜像、签名验证、扫描通过
  才允许运行。

## 7. 回归矩阵

| 用例 | 仅授权隔离主机 | 期望 |
|:---|:---|:---|
| privileged / socket 挂载容器创建 | 是 | 被准入策略拒绝 |
| 非 root 容器写根文件系统 | 是 | 被拒绝（只读根） |
| 添加危险 capability / 取消 seccomp | 是 | 被准入策略拒绝 |
| 未签名 / 未扫描镜像运行 | 是 | 被准入策略或 runtime 拒绝 |
| 远程 API 明文访问 | 是 | 拒绝 / 不可达 |
| 普通用户访问 runtime socket | 是 | 权限拒绝 |
| 超内存 / CPU 上限 | 是 | 被 cgroup 限制 |

以上动态用例**不在本 skill 的脚本中执行**，只在获得批准后由执行侧按范围进行。

## 8. 报告模板

```text
Finding: <标题>
宿主机 / runtime / 容器或镜像 / 环境: <...>
证据: <导出文件:字段=值> / <UNVERIFIED>
时间（UTC）: <...>
问题: <配置缺口与影响，不写逃逸 / 提权步骤>
严重度: <high / medium / low / info>（依据编排器补偿控制与业务影响）
根因修复: <daemon / 容器 / 镜像 / 准入配置改法>
回归验证: <只读导出复核字段 + 授权隔离主机上的无害用例>
负责人 / 期限: <...>
```

收尾检查：报告与导出已脱敏；未连接 runtime socket、未启动 / exec 容器、未拉取镜像、未修改
任何主机配置；所有 `UNVERIFIED` 项单列待补；`0 条候选` 不写成「已验证安全」。
