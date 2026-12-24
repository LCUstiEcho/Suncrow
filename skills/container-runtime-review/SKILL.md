---
name: container-runtime-review
description: >
  Read-only, evidence-first review of container host runtime posture from local exports: Docker,
  Podman or containerd daemon exposure (remote API without TLS, insecure registries, user
  namespace remapping, inter-container communication, authorization plugin, rootless, live-restore,
  auditd, default seccomp, runtime socket group membership) and per-container hardening:
  privileged mode, runtime socket mounts, host PID / network / IPC namespaces, root user,
  writable root filesystem, capability drop and add, no-new-privileges, seccomp and AppArmor
  profiles, host path mounts, exposed devices, memory and CPU limits, latest tag, digest pinning,
  image signature and vulnerability scan status. Use for authorized reviews of hosts you own.
  Parses local exports only; never connects to a runtime socket, starts or executes containers,
  pulls images or changes host configuration.
---

# 容器运行时安全姿态评审（Container runtime posture review）

对自有或已获书面授权的容器宿主机（Docker、Podman、containerd 等）做一次**只读、证据优先**的
运行时姿态评审：从 daemon 配置、容器运行参数、镜像清单与主机导出中，核对 daemon 暴露面、
容器逃逸面、能力与内核加固、挂载与设备、资源上限与镜像供应链状态。产出：宿主机与容器清单、
原始证据快照、姿态矩阵、风险优先级、可验证的修复与回归计划。

本 skill 与 Suncrow 无关，可在任意环境使用；脚本只解析本地 JSON / JSONL 导出，不连接
Docker / Podman / containerd socket，不启动 / 停止 / exec 容器，不拉取镜像，不调用 daemon API，
不修改任何主机配置。

## 与相邻 skill 的分工

- `cloud-container-review`：托管 Kubernetes（EKS / AKS / GKE 等）上的工作负载、RBAC、
  Pod 安全与 NetworkPolicy；本 skill 评宿主机 runtime / daemon 与单个容器的运行参数，
  不重复集群编排层授权。
- `container-registry-review`：镜像仓库控制面（认证、签名、扫描、保留）；本 skill 只看
  宿主机侧镜像是否签名 / 固定 digest / 扫描通过，不重复仓库配置。
- `cicd-pipeline-review`：流水线权限、runner 与构建隔离；本 skill 不评 CI 配置，只关注
  构建 / 运行在宿主机上的 daemon 与容器姿态。
- `cloud-iac-review`：主机 / 集群的 IaC 源码与漂移；本 skill 以**部署后的运行配置**为准。
- `network-service-review`：暴露端口与服务清单（含 daemon API 端口 2375 / 2376 是否可达）；
  本 skill 评 daemon 自身是否启用远程 API、TLS 与授权插件。
- `crypto-secrets-review`：密钥 / 凭据生命周期；本 skill 只评镜像签名状态与 daemon 信任的
  不安全 registry，不处理签名私钥本身。
- `supply-chain-intake-review`：引入新基础镜像前的尽调；本 skill 看已在宿主机上的镜像。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的宿主机、daemon、容器与镜像；记录主机名、runtime
  类型与版本、环境、容器范围、导出时间（UTC）与证据来源。预发 / 测试结论不外推到生产。
- **只读离线**：优先使用 daemon 配置导出（如 `daemon.json` 的只读视图）、`docker inspect` /
  Podman inspect 导出、主机基线导出与控制台清单；脚本不连接任何 runtime socket。
- **不主动探测**：不连接 daemon API、不尝试未授权端口、不启动特权容器、不 exec 进容器、
  不挂载 hostPath、不触发设备或内核模块、不拉取 / 运行镜像；动态验证仅在明确授权的隔离
  主机由具备执行能力的 agent 进行。
- **不执行写操作**：不修改 daemon 配置、不重启 runtime、不改容器参数、不打 tag、不删除镜像；
  修复建议交授权方实施。
- **最小化敏感数据**：导出与报告不写环境变量中的凭据、镜像层内容、宿主机密钥、业务数据或
  完整命令行参数；使用稳定别名与脱敏摘要。本 skill 不读取容器内文件系统。
- **导出不等于生效**：daemon 默认值、编排器注入的参数与主机级 LSM 状态可能未出现在导出中；
  缺字段按 `UNVERIFIED` 处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写配置缺口、证据与根因修复，不写特权容器逃逸、socket 挂载
  利用、设备滥用或 capability 提权步骤。

## Workflow

1. **范围与主机清单**
   - 列出宿主机名 / 实例 ID、runtime 类型与版本、环境、角色（构建机、运行节点、集群节点）、
     daemon 监听方式、容器与镜像范围；记录导出时间（UTC）。
   - 标注导出类型（daemon 配置、inspect 导出、基线导出、人工清单）与覆盖范围；未导出的主机 /
     容器单列 `UNVERIFIED`。

2. **Daemon 暴露面与远程 API**
   - 是否启用 TCP 远程 API；若启用是否强制 TLS 客户端认证与证书校验，是否对公网 / 不可信
     网络可达（端口暴露细节交 `network-service-review`）。
   - 是否信任不安全 registry（明文 HTTP）；是否存在遗留的 `insecure-registries` 条目。
   - 请求授权插件（authorization plugin）是否启用；是否只信任受控镜像源。

3. **Daemon 默认加固**
   - user namespace remapping、rootless 模式、live-restore、默认 seccomp / AppArmor 是否按
     基线启用；`icc`（容器间通信）是否被关闭或由网络策略收敛。
   - 运行 runtime socket 的 group（如 `docker`）成员是否最小化；普通用户加入即等价 root，
     应列为高危治理项。
   - 主机 auditd / daemon 审计是否启用；daemon 日志与事件是否投递到受控 sink。

4. **容器逃逸面与命名空间**
   - 是否 `privileged`；是否挂载 runtime socket（`docker.sock`、`podman.sock`、
     `containerd.sock`、`crio.sock`）——等价宿主机 root。
   - 是否共享 host PID / network / IPC / UTS / user namespace；是否 `hostPath` 挂载敏感路径
     （`/etc`、`/var/lib`、`/proc`、`/sys`、`/dev`、云元数据路径）。
   - 是否暴露宿主设备（`/dev/sda`、`/dev/kvm`、`/dev/mem` 等）；是否需要 `--device`。

5. **容器内核与身份加固**
   - 是否以 root 运行或未显式指定非 root 用户；是否允许写根文件系统。
   - Linux capabilities：是否 `--cap-drop ALL`；是否添加危险 capability（`SYS_ADMIN`、
     `NET_ADMIN`、`SYS_PTRACE`、`SYS_MODULE`、`DAC_READ_SEARCH`、`SYS_RAWIO` 等）。
   - 是否设置 `no-new-privileges`；seccomp 与 AppArmor 是否使用默认 / 受限 profile 而非
     `unconfined`。
   - 是否存在可被用作宿主逃逸的挂载或内核接口；证书与主机基线项交其他 skill，但在报告中
     记录与本 skill 相关的逃逸面。

6. **资源上限与可用性**
   - 内存、CPU、PID、文件描述符、磁盘配额是否设置正数上限；缺失时是否可能拖垮宿主机。
   - 是否配置健康检查、重启策略、日志轮转 / 大小上限；是否避免单容器占满宿主日志盘。
   - 记录资源限制与调度器 / 编排层限制的优先级，不把未导出当无限制或已限制。

7. **镜像供应链状态（宿主机侧）**
   - 容器与镜像是否固定 digest；是否使用 `latest` 或无显式 tag；是否允许可变 tag 覆盖。
   - 镜像是否签名 / 是否经过签名验证；扫描状态是否通过（未扫描、失败、缺失均为缺口）。
   - 是否使用最小基础镜像、是否以非 root 运行、是否包含构建工具 / 调试工具（治理项）。
   - 镜像来源与仓库侧控制交 `container-registry-review`；本 skill 只记录宿主机侧状态。

8. **证据、优先级与修复**
   - 先确认授权与业务影响，再按：`privileged`、挂载 runtime socket、host PID、dangerous
     capability、不安全 registry、远程 API 无 TLS → host network / IPC、root 用户、seccomp
     关闭、hostPath / 设备暴露、未签名 / 未扫描镜像、daemon 不安全默认 → 资源上限、latest /
     digest、socket group、审计、rootless / live-restore 等治理项。
   - 每条 finding 写：宿主机、runtime、容器 / 镜像名、环境、字段与原始值或脱敏摘要、证据时间
     （UTC）、为什么构成风险、根因修复位置、回归验证方式与负责人。
   - 明确区分「显式为不安全」「已核对的控制」「未导出（`UNVERIFIED`）」。

## Evidence and Uncertainty

- 证据形态：`导出名 / 来源 + 宿主机 / runtime + 容器或镜像名 + 字段路径 + 原始值或脱敏摘要 +
  时间（UTC）`。优先保留机器可核对的导出字段。
- 状态分级：`已确认（证据: …）`、`假设（待验证）`、`UNVERIFIED`、`UNABLE TO CITE`；不编造
  daemon 配置、容器参数、镜像签名或扫描结果。
- 编排器（Swarm / Nomad / Kubernetes）可能注入额外安全上下文；宿主机导出未包含时标
  `UNVERIFIED`，不能据此断言容器实际以 root 或 privileged 运行。
- 规则输出是**启发式候选**，需结合主机基线、编排器配置、内核 LSM 与业务上下文人工定级。

## Verification

- [ ] 授权范围、宿主机、runtime 版本、容器 / 镜像范围与证据时间已记录。
- [ ] 已核对 daemon 远程 API、TLS、不安全 registry 与授权插件。
- [ ] 已核对 userns remap、rootless、live-restore、icc、默认 seccomp / AppArmor、auditd。
- [ ] 已核对 runtime socket group 成员与主机非 root 用户权限边界。
- [ ] 已核对 privileged、runtime socket 挂载、host PID / network / IPC、hostPath 与设备暴露。
- [ ] 已核对运行用户、根文件系统、capabilities、no-new-privileges、seccomp 与 AppArmor。
- [ ] 已核对内存 / CPU 上限、日志与健康检查。
- [ ] 已核对镜像 digest / tag、签名与扫描状态。
- [ ] 所有结论有证据或明确标记 `UNVERIFIED`；未连接 socket、未启停或 exec 容器、未改主机配置。

## 可执行检查（离线脚本）

[`scripts/check_container_runtime_posture.py`](scripts/check_container_runtime_posture.py) 是本
skill 自带的只读、离线检查脚本：解析本地 JSON / JSONL 姿态导出，不联网、不连接 runtime
socket、不启停容器、不拉取镜像、不修改输入。

```bash
python skills/container-runtime-review/scripts/check_container_runtime_posture.py --input runtime-posture.json
python skills/container-runtime-review/scripts/check_container_runtime_posture.py --input ./exports --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 31 条规则覆盖 privileged、runtime socket 挂载、host PID / network / IPC、root 用户、
  可写根文件系统、未 drop ALL capability 与危险 capability、no-new-privileges、seccomp /
  AppArmor、hostPath、设备暴露、内存 / CPU 上限、latest / digest、签名与扫描状态，以及 daemon
  远程 API、不安全 registry、userns remap、icc、授权插件、rootless、live-restore、socket
  group、auditd 与默认 seccomp。
- 输入结构见脚本 docstring；缺失核心字段按 `CTR-INCOMPLETE-POSTURE`（info）列出，不把缺失
  字段当成安全。
- 输出只是**启发式候选**，必须结合主机基线、编排器安全上下文与业务上下文人工确认；单元测试
  `tests/test_check_container_runtime_posture.py` 在仓库夹具上离线实跑通过，**未在真实
  Docker / Podman / containerd 主机上实跑**。

## References

- [`references/runtime-review-checklist.md`](references/runtime-review-checklist.md) — 主机清单、
  daemon 暴露与加固、容器命名空间 / 挂载 / 设备、能力与内核加固、资源上限、镜像状态与治理检查表。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) — 只读
  导出证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式、回归与报告模板。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- CIS Docker Benchmark / CIS Benchmarks: <https://www.cisecurity.org/cis-benchmarks>
- Docker Engine security documentation: <https://docs.docker.com/engine/security/>
- Podman security documentation: <https://docs.podman.io/en/latest/markdown/podman.1.html>
- containerd documentation: <https://containerd.io/docs/>
- NIST SP 800-190 Container Security Guide: <https://csrc.nist.gov/pubs/sp/800/190/final>

## 维护信息

- 可执行层：`scripts/check_container_runtime_posture.py` 自研离线只读脚本；单元测试
  `tests/test_check_container_runtime_posture.py` 在仓库夹具上离线实跑通过，**未在真实
  Docker / Podman / containerd 主机上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实目标实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源（仅选题方向，reference only，no text copied）：
  `mukul975/Anthropic-Cybersecurity-Skills` 的 `hardening-docker-daemon-configuration`、
  `hardening-docker-containers-for-production`、`performing-docker-bench-security-assessment`
  （Apache-2.0，commit `87435c9`）；正文、references 与脚本均为自有措辞 / 自写实现，未复制
  上游正文、脚本或 payload。
