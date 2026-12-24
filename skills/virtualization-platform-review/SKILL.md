---
name: virtualization-platform-review
description: >
  Read-only review of virtualization posture from local exports: hypervisor / management version, EOL,
  patches; admin exposure, MFA, source restriction, SSH, ESXi Shell, lockdown mode, DCUI, session
  timeout, default accounts; SSO and MFA enforcement, local ESXi accounts, lockout, password policy,
  over-privileged roles, broad vCenter permissions, service account least privilege; TLS floor,
  certificates; management / storage / vMotion network isolation, nested hypervisor, VNC and VM
  console exposure, port group promiscuous mode, MAC changes, forged transmits; iSCSI CHAP, NFS
  exports, SMB signing, datastore encryption, snapshots, backup / restore testing; guest tools,
  clipboard, drag-and-drop, shared folders, USB passthrough, nested virtualization; cluster HA, host
  isolation response, host profile and patch drift, syslog, NTP, audit logging, retention. Covers
  vSphere / ESXi, Hyper-V, Proxmox VE, KVM / libvirt etc. Local exports only; never connects to hosts,
  logs in, opens consoles or changes config.
---

# 虚拟化平台安全姿态评审（Virtualization platform posture review）

对自有或已获书面授权的虚拟化管理平台与宿主机集群做一次**只读、证据优先**的姿态评审：从
vCenter / Hyper-V / Proxmox / KVM 的配置导出、权限清单、网络与存储配置、虚拟机硬件与 guest
集成设置、备份与监控配置中，核对管理面暴露、身份与权限、网络隔离与二层策略、存储与备份、
guest 隔离、运维韧性与审计。产出：平台与集群清单、证据快照、姿态矩阵、风险优先级与可验证
的修复 / 回归计划。

本 skill 与 Suncrow 无关，适用于 VMware vSphere / ESXi（含 vCenter）、Microsoft Hyper-V、
Proxmox VE、KVM / libvirt 及同类虚拟化平台；脚本只解析本地 JSON / JSONL 导出，不连接
vCenter / ESXi / Hyper-V / Proxmox / KVM 主机、不登录、不枚举权限、不打开控制台、不探测
VNC / API 端口、不修改任何配置。

## 与相邻 skill 的分工

- `cloud-container-review` 与 `container-runtime-review`：容器工作负载与运行时隔离（含
  containerd / Docker / CRI-O 的逃逸面）；本 skill 只评传统虚拟机管理平台与宿主机，不重复
  容器运行时基线。
- `hardware-firmware-review` 与 `uefi-secure-boot-review`：服务器固件、BMC / IPMI 与 UEFI Secure
  Boot；本 skill 只把 hypervisor 版本 / 补丁与 guest 固件集成设置作为姿态项，不评 BMC 与固件
  启动链。
- `network-internal-review`：内网分段与横向移动；本 skill 只评管理 / 存储 / vMotion 网络隔离与
  虚拟交换机端口组策略，不重复通用内网评估。
- `network-service-review`：主机层面服务暴露（SSH / RDP / 数据库等）；本 skill 只评虚拟化管理
  面与 console 暴露（host client、API、VNC、DCUI）。
- `identity-ad-review` 与 `identity-sso-review`：目录服务与 SSO / MFA 策略；本 skill 只把平台是否
  接入 SSO / 是否强制 MFA、权限是否过宽作为姿态项。
- `crypto-tls-review`：通用 TLS 与证书方法论；本 skill 只评管理面 TLS 下限与证书状态。
- `database-security-review`、`cloud-storage-review`：数据库与云存储；本 skill 只评虚拟化数据
  存储（iSCSI / NFS / SMB / vSAN / 本地盘）的访问控制与加密。
- `vuln-triage` / `pentest-report`：姿态缺口作为候选交它们研判与成报；本 skill 不写 finding 状态。

## 授权与安全边界

- **授权范围**：只评审自有或已获书面授权的平台、集群、宿主机、数据存储与 guest；记录产品 /
  版本 / 构建号、环境、导出时间（UTC）与证据来源。预发 / 测试结论不外推到生产。
- **只读离线**：只读取配置导出、PowerCLI / API 只读导出、权限清单、主机配置备份与运维记录。
- **不主动探测**：不连接 vCenter / ESXi / Hyper-V / Proxmox / KVM、不登录、不枚举账号或权限、
  不打开 VNC / Web Console、不访问 DCUI / iLO / iDRAC、不探测 API 或管理端口。
- **不执行写操作**：不创建 / 删除 / 迁移 VM、不挂载 ISO 或共享文件夹、不改端口组安全策略、
  不改权限或角色、不改 HA / DRS / 备份配置；修复建议交授权方实施。
- **不做逃逸验证**：不提供或执行 guest 逃逸、VM 越权、容器 / 嵌套虚拟化逃逸的利用步骤；如确需
  动态验证，只在明确授权且隔离的实验集群中，由具备执行能力的 agent 按授权范围用无害 canary
  证明，且不得在生产进行。
- **最小化敏感数据**：导出与报告不写管理员口令、SSH 密钥、Kerberos keytab、kubeconfig、证书
  私钥、加密密钥、guest 内的业务数据或用户 PII；使用稳定别名与脱敏摘要。
- **导出不等于生效**：权限可能继承自组与角色、端口组策略可能被 distributed switch 上层覆盖、
  主机可能处于 maintenance mode 或断开状态；未导出的集群 / 主机 / 数据存储按 `UNVERIFIED`
  处理，`0 条候选` 只表示未命中规则，不表示安全。
- **不出具可利用细节**：finding 写控制缺口、证据与根因修复，不写逃逸、提权、绕过认证或破坏
  可用性的步骤。

## Workflow

1. **范围与平台清单**
   - 列出平台产品 / 版本 / 构建号 / 补丁级别、部署形态（自建 / 超融合 / 公有云专用宿主机）、
     集群与宿主机数量、环境、管理地址与授权范围。
   - 记录导出源（vCenter 配置、主机配置、权限清单、网络 / 存储配置、备份与监控配置）、哈希与
     导出时间（UTC）；未覆盖的集群 / 主机 / 数据存储单列 `UNVERIFIED`。
2. **版本与补丁**
   - hypervisor 与管理平台版本受支持、不在 EOL、构建年龄在 SLA 内（≤ 180 天）；主机满足补丁
     基线，无长期漂移。
3. **管理面暴露与本地访问**
   - 管理界面、host client、API 不对公网开放；管理来源限制在跳板 / 管理网段；管理员强制 MFA。
   - SSH 与 ESXi Shell 默认关闭并按需临时开启；启用 lockdown mode；DCUI 访问受控；默认账号
     禁用；本地管理员账号最小化。
4. **身份、权限与 SSO**
   - 接入企业 SSO / 目录并强制 MFA；限制本地 ESXi 账号；登录失败锁定与强口令策略；禁止共享
     管理员账号；按最小权限分配角色，无过宽权限与过权 service account。
5. **证书与会话**
   - 管理面 TLS ≥ 1.2；证书由受信 CA 签发、有效、非自签、未临近到期（> 30 天）；API / console
     会话空闲超时 ≤ 60 分钟并回收陈旧会话。
6. **网络与二层隔离**
   - 管理、存储、vMotion 网络相互隔离并与业务 / 不可信网络分离；嵌套 hypervisor 不对不可信网络
     暴露；VNC 与 VM Web Console 不对公网开放。
   - 端口组默认拒绝 promiscuous mode、MAC 地址更改与 forged transmits，仅对确有需要的
     监控 / 网络设备端口组例外并登记。
7. **存储、快照与备份**
   - iSCSI 启用 CHAP；NFS 导出按主机网段限制；SMB 要求签名；数据存储 / VM 加密；快照不过旧
     （≤ 30 天）不过深（≤ 3 层）；备份启用并定期做恢复演练。
8. **guest 集成隔离与运维韧性**
   - guest 集成组件保持更新；默认禁止剪贴板共享、拖放、共享文件夹、USB 直通与嵌套虚拟化，
     确有需要的业务单独登记。
   - 集群启用 HA 并配置主机隔离响应；平台配置定期备份；主机符合加固 profile 与补丁基线；
     远程 syslog、可信 NTP、审计日志开启且保留 ≥ 90 天。
9. **输出与交接**
   - 生成平台 / 集群 × 控制项矩阵、按严重度排序的候选、每项只读证据与根因修复；交
     `vuln-triage` / `pentest-report`。

## Evidence and uncertainty

- 每个结论引用来源：导出文件路径、字段路径、集群 / 主机 / 端口组别名或控制台记录。
- 区分 `已确认（证据: …）` 与 `假设（待验证）`；确认不了的写 `UNVERIFIED`，不把平台默认值当成
  已配置的安全控制。
- 缺失关键字段时脚本输出 `VIRT-INCOMPLETE-POSTURE`（info）；`--fail-on info` 可把完整性作为
  门禁。
- 不编造 CVE、主机数量、规则命中数或工具输出。

## 可执行检查（离线脚本）

```powershell
python skills/virtualization-platform-review/scripts/check_virtualization_platform.py --input ./exports/virtualization.json
python skills/virtualization-platform-review/scripts/check_virtualization_platform.py --input ./exports --json --fail-on high
python skills/virtualization-platform-review/scripts/check_virtualization_platform.py --list-rules
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；
  `2` 用法错误、解析失败或没有可识别结构。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 当前 62 条规则覆盖版本 EOL / 陈旧 / 不受支持、管理面公网暴露 / MFA / 来源限制 / SSH /
  ESXi Shell / lockdown mode / DCUI / host client / API / 会话超时与陈旧会话 / 默认账号 /
  本地管理员扩散、SSO / MFA / 本地 ESXi 账号 / 锁定 / 口令策略 / 共享管理员 / 过权角色 /
  过宽 vCenter 权限 / service account 权限、TLS 下限 / 证书无效 / 自签 / 临近到期、管理 /
  存储 / vMotion 网络隔离 / 嵌套 hypervisor 暴露 / VNC / VM Console / 端口组 promiscuous /
  MAC 更改 / forged transmits、iSCSI 认证 / NFS 限制 / SMB 签名 / 数据存储加密 / 快照年龄与
  链深 / 备份启用与恢复演练、guest 工具 / 剪贴板 / 拖放 / 共享文件夹 / USB 直通 / 嵌套虚拟化、
  HA / 主机隔离响应 / 配置备份 / 加固与补丁漂移、远程 syslog / NTP / 审计日志 / 保留期与完整度。
- 输入结构见脚本 docstring；缺失核心字段按 `VIRT-INCOMPLETE-POSTURE`（info）列出，不把缺失
  字段当成安全。
- 输出只是**启发式候选**，必须结合平台实际配置、角色继承与业务上下文人工确认；单元测试
  `tests/test_check_virtualization_platform.py` 在仓库夹具上离线实跑通过，**未在真实虚拟化
  平台上实跑**。

## References

- [`references/virtualization-platform-review-checklist.md`](references/virtualization-platform-review-checklist.md) —
  `VIRT-1..VIRT-50`：范围与平台清单、版本与补丁、管理面暴露、身份与权限、证书与会话、网络与
  二层隔离、存储 / 快照 / 备份、guest 集成隔离与运维韧性、输出与交接。
- [`references/verification-and-remediation.md`](references/verification-and-remediation.md) —
  只读证据格式、最小 JSON 示例、证据分级、优先级、根因修复模式与回归矩阵。

外部资料（只作概念映射；具体默认值、参数与产品行为以官方最新文档为准）：

- VMware vSphere Security Configuration Guide / vSphere Hardening:
  <https://www.vmware.com/security/hardening-guides.html>
- VMware vSphere 官方文档（Lockdown Mode、Host Profiles、vCenter 权限）:
  <https://techdocs.broadcom.com/us/en/vmware-cis/vsphere/vsphere.html>
- Microsoft Learn — Hyper-V security / hardening:
  <https://learn.microsoft.com/en-us/windows-server/virtualization/hyper-v/plan/plan-for-deploying-windows-server-2016-hyper-v>
- Proxmox VE 官方文档（Administration Guide、Firewall、User Management）:
  <https://pve.proxmox.com/pve-docs/>
- libvirt 官方文档（Domain XML、security labels、sVirt）:
  <https://libvirt.org/docs.html>
- NIST SP 800-125（Guide to Security for Full Virtualization Technologies）:
  <https://csrc.nist.gov/pubs/sp/800/125/final>

## 维护信息

- 可执行层：`scripts/check_virtualization_platform.py` 自研离线只读脚本；单元测试
  `tests/test_check_virtualization_platform.py` 在仓库夹具上离线实跑通过，**未在真实虚拟化
  平台上实跑**。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论、检查表、修复模板与脚本均为自研，**未做真实环境实验验证**；外部官方文档
  只作概念映射并链接官方页面，未复制原文。
- 上游来源：gap-driven 自有选题（`cloud-container-review` / `container-runtime-review` 覆盖
  容器，`hardware-firmware-review` / `uefi-secure-boot-review` 覆盖固件与启动链，而虚拟机管理
  平台、hypervisor 与 guest 集成隔离没有专门落点）；概念对照 NIST SP 800-125 与 VMware /
  Microsoft / Proxmox / libvirt 官方文档。未复制任何上游正文、payload 或脚本。
