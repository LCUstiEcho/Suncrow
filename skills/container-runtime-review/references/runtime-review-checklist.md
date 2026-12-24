# 容器运行时安全评审检查表

按第 1–8 节顺序评审。每条检查项记录：结论（通过 / 缺口 / `UNVERIFIED`）、证据来源（导出文件、
字段路径、容器 / 镜像名）与验证时间（UTC）。`CTR-*` 规则 id 见脚本 `--list-rules`；本表编号
只用于引用。

## 1. 范围与主机清单

- [ ] `CT-1` 记录宿主机名 / 实例 ID、runtime 类型与版本（Docker、Podman、containerd、CRI-O）、
  环境与角色（构建机、运行节点、集群节点）。
- [ ] `CT-2` 列出容器、镜像、daemon 监听方式（unix socket / TCP / 无守护进程 rootless）与范围。
- [ ] `CT-3` 记录导出类型（daemon 配置、inspect 导出、基线导出、人工清单）、版本 / 哈希与
  时间（UTC）。
- [ ] `CT-4` 标注编排器（Swarm、Nomad、Kubernetes）注入的安全上下文是否已包含在导出中。
- [ ] `CT-5` 未导出的主机 / 容器 / daemon 配置单列 `UNVERIFIED`。

## 2. Daemon 暴露面与远程 API

- [ ] `CT-6` 是否启用 TCP 远程 API；若启用是否要求 TLS 客户端认证与证书校验。
- [ ] `CT-7` 远程 API 是否对公网 / 不可信网络可达（端口暴露交 `network-service-review`）。
- [ ] `CT-8` `insecure-registries` 是否非空；是否允许明文 HTTP 拉取 / 推送。
- [ ] `CT-9` daemon 请求授权插件是否启用；是否只信任受控镜像源。
- [ ] `CT-10` daemon 是否暴露实验性 / 调试端点；是否禁用不必要的插件。

## 3. Daemon 默认加固

- [ ] `CT-11` user namespace remapping 是否启用；是否与镜像层映射兼容并有回退计划。
- [ ] `CT-12` daemon 是否以 rootless 模式运行；若否，记录原因与补偿控制。
- [ ] `CT-13` `icc`（容器间通信）是否关闭；开启时是否由网络策略收敛。
- [ ] `CT-14` 默认 seccomp / AppArmor / SELinux 是否启用；是否使用 `unconfined`。
- [ ] `CT-15` live-restore 是否启用；daemon 重启对容器与日志的影响是否可接受。
- [ ] `CT-16` runtime socket group（如 `docker`）成员是否最小化；普通用户加入即等价 root。
- [ ] `CT-17` 主机 auditd / daemon 审计是否启用；日志是否投递到受控 sink。

## 4. 容器逃逸面与命名空间

- [ ] `CT-18` 是否存在 `privileged` 容器；是否确有必要并经审批。
- [ ] `CT-19` 是否挂载 runtime socket（`docker.sock`、`podman.sock`、`containerd.sock`、
  `crio.sock`）；是否使用只读代理 / 受限 API 替代。
- [ ] `CT-20` 是否共享 host PID namespace；是否共享 host network / IPC / UTS / user namespace。
- [ ] `CT-21` 是否存在 hostPath 挂载；是否挂载 `/etc`、`/var/lib`、`/proc`、`/sys`、`/dev`、
  云元数据路径等敏感路径。
- [ ] `CT-22` 是否暴露宿主设备（`/dev/sda`、`/dev/kvm`、`/dev/mem` 等）；是否确有必要。
- [ ] `CT-23` 是否启用 `--pid=host`、`--network=host` 等隐式宿主访问；是否与业务需求匹配。

## 5. 容器内核与身份加固

- [ ] `CT-24` 容器是否以 root 运行或未显式指定非 root 用户（`user`、`runAsUser`）。
- [ ] `CT-25` 根文件系统是否只读；可写路径是否限制在受控卷 / tmpfs。
- [ ] `CT-26` 是否 `cap_drop: ALL`；是否添加危险 capability（`SYS_ADMIN`、`NET_ADMIN`、
  `SYS_PTRACE`、`SYS_MODULE`、`DAC_READ_SEARCH`、`DAC_OVERRIDE`、`SYS_RAWIO`、`SYS_BOOT` 等）。
- [ ] `CT-27` 是否设置 `no-new-privileges`。
- [ ] `CT-28` seccomp 是否使用 runtime/default 或受限 profile；AppArmor / SELinux 是否启用。
- [ ] `CT-29` 是否使用 `--privileged` 的替代方案（精确 capability / device）；是否存在可被
  滥用为逃逸面的内核接口挂载。

## 6. 资源上限与可用性

- [ ] `CT-30` 内存、CPU、PID、文件描述符、磁盘配额是否设置正数上限。
- [ ] `CT-31` 是否配置健康检查与合理的重启策略。
- [ ] `CT-32` 日志驱动、轮转与大小上限是否配置；是否避免占满宿主盘。
- [ ] `CT-33` 记录编排层 / cgroup 限制与导出字段的优先级，不把未导出当无限制或已限制。

## 7. 镜像供应链状态（宿主机侧）

- [ ] `CT-34` 容器与镜像是否固定 digest；是否使用 `latest` 或无显式 tag。
- [ ] `CT-35` 镜像是否签名 / 是否经过签名验证；未签名为缺口。
- [ ] `CT-36` 镜像扫描状态是否为通过；未扫描、失败、缺失均为缺口。
- [ ] `CT-37` 是否使用最小基础镜像与非 root 用户；是否包含构建工具 / 调试工具（治理项）。
- [ ] `CT-38` 镜像来源与仓库侧控制交 `container-registry-review`；本表只记录宿主机侧状态。

## 8. 证据、优先级与治理

- [ ] `CT-39` 每条 finding 含：宿主机、runtime、容器 / 镜像名、字段与原始值或脱敏摘要、
  时间（UTC）、影响、根因修复位置与负责人。
- [ ] `CT-40` 明确区分「显式为不安全」「已核对的控制」「未导出（`UNVERIFIED`）」。
- [ ] `CT-41` 修复按根因：去特权、去 socket 挂载、去 host namespace、非 root、drop ALL +
  最小 add、只读根文件系统、seccomp / AppArmor、资源上限、digest 与签名 / 扫描门禁。
- [ ] `CT-42` 回归通过只读导出复核配置，并在授权隔离主机验证拒绝路径（不执行逃逸利用）。
- [ ] `CT-43` 报告与导出已脱敏；`0 条候选` 不被写成「已验证安全」。
