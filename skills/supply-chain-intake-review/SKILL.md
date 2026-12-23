---
name: supply-chain-intake-review
description: >
  Pre-intake due diligence for third-party artifacts entering a build, agent or production environment:
  packages and lockfiles, container images, AI models, datasets and CI actions. Checks package-name
  ownership and typosquatting, dependency confusion, version and hash pinning, maintainer and release
  provenance, install-time scripts, license compatibility, and quarantine / SBOM expectations. Use when
  asked to vet a dependency, model or dataset, review a lockfile or SBOM, or decide whether an upstream
  artifact is safe to adopt. Not for Suncrow's mandatory approval gate before running third-party
  exploit / PoC code (use third-party-code-review), and not for source-code vulnerability auditing
  (use codeaudit).
---

# 供应链引入评审（intake due diligence）

在第三方制品进入构建、agent 或生产环境之前，先回答三个问题：**它是谁发布的、它运行时会做什么、引入后我们能否约束和追溯它**。
产出：一份可复核的 intake 记录（结论四档之一）、证据清单、固定与追溯要求、复审触发条件。
本 skill 与 Suncrow 无关，可在任意环境使用；只做只读尽调与准入建议，**不执行安装脚本，不运行上游提供的安装命令**。

## 与相邻 skill 的分工

- `third-party-code-review`（Suncrow 内置）：在 Suncrow 环境中，使用第三方代码（公开 exploit / PoC、gist、克隆仓库、pip / npm / go 包、管道脚本）**之前必须走的审批门禁**。本 skill 是通用的「制品引入前尽调」，不替代它；在 Suncrow 里要运行第三方 exploit / 脚本，先走 `third-party-code-review`。
- `llm-app-security-review`：评审自有 LLM 应用的安全；本 skill 只看「外部来的包 / 镜像 / 模型 / 数据集值不值得引入、怎样引入才可控」。
- `codeaudit`：对源码做漏洞审计；本 skill 不审业务逻辑漏洞，只审来源、完整性、安装期行为、许可与可追溯性。需要读源码时可按 `codeaudit` 的方法取证，但结论只用于准入。

## 适用前提

- 明确引入对象、目标环境（哪个构建 / 哪个 agent / 哪个运行时）、它将来能接触到的数据与凭据，以及谁有权批准。
- **只读尽调**：不安装、不执行 `setup.py` / `postinstall` / `docker run` / 模型加载。确需在隔离环境验证时，写明隔离边界（无网络、无凭据、一次性环境）与批准人，用完销毁。
- 不把来源不明的制品放进你的机器或仓库；记录元数据、哈希与文本清单即可。
- 不把真实凭据、私有仓库 token 或客户数据写进 intake 记录；仓库地址与公开维护者标识可以记录。

## Workflow

1. **确认对象与接触面**
   - 制品类型：包（npm / PyPI / Go / Maven / NuGet / crates / GitHub Action 等）、容器镜像、模型权重、数据集、浏览器扩展或脚本。
   - 它将获得什么能力：能否执行安装脚本、是否进生产镜像、是否接触凭据 / 网络 / 文件系统、是否面向最终用户。
   - 记录请求人与批准人、目标版本（精确版本号或 digest，不接受「latest」）。

2. **身份与来源核验**（逐项清单见 [`references/intake-checklist.md`](references/intake-checklist.md)）
   - 坐标是否属于官方命名空间或组织 scope；名称是否有拼写近似、连字符 / 下划线变体、同形字、大小写混淆。
   - 包主页、仓库地址、发布者是否一致；registry 是否为官方源或组织内部镜像。
   - 维护者与发布时间线：新注册账号、突然接手、长期无维护后突然发版、版本号跳变、描述与内容不符。
   - registry 若提供签名、来源证明（如 provenance / attestation）或发布回执，记录是否启用与验证结果；不可得就写「不可得」，不要假设存在。

3. **完整性与依赖图**
   - 是否有锁文件与完整性哈希（lockfile integrity / digest）；是否精确固定版本；传递依赖是否同样锁定。
   - 是否存在版本范围、`latest`、git 分支 / URL、未固定的镜像 tag。
   - 私有包名是否可能在公共源被抢注（依赖混淆）；内部源与公共源的解析顺序与 scope 配置。
   - 该依赖是直接还是传递引入、由谁引入、能否换成更窄的替代。

4. **制品行为与内容**（按制品类型的检查项见 [`references/intake-checklist.md`](references/intake-checklist.md)）
   - 包：安装期脚本（`preinstall` / `install` / `postinstall` / `prepare` 等）、平台二进制包与源码包差异、是否含原生库或混淆代码、构建时是否再下载内容。
   - 镜像：基础镜像来源与 digest、是否以 root 运行、是否含包管理器与 shell、构建是否可复现、是否多阶段构建。
   - 模型：权重格式（可执行格式如 pickle 类有反序列化风险，优先安全格式如 safetensors）、来源与哈希、tokenizer 与自定义代码、是否需要开启远程代码信任开关（如 `trust_remote_code`）。
   - 数据集：来源、采集与许可、谁能写入（投毒面）、是否含个人数据或受限内容、版本是否固定。
   - 记录实际检查了什么（只读解包 / 元数据 / 哈希），没检查的写 `UNVERIFIED`。

5. **许可与合规**（判定口径见 [`references/provenance-license.md`](references/provenance-license.md)）
   - 是否有 LICENSE 文件与 SPDX 标识；与组织的使用方式（内部使用 / 对外分发 / SaaS）是否兼容；是否需要 NOTICE / 版权声明随行。
   - 模型与数据集的使用条款：是否禁止商用、是否要求署名、是否对输出有额外限制。
   - 没有 LICENSE 的制品：默认只登记、不复用、不分发；取得书面许可前按「不可引入」处理。本文与 references 不是法律意见，对外分发场景请法务确认。

6. **准入结论与约束**
   - 给出四档之一：**接受** / **接受并附带约束** / **隔离待验证** / **拒绝**，写明理由与证据。
   - 约束示例：精确固定版本 + 哈希、禁用安装期脚本（参数以你环境实际支持为准，不写未验证命令）、只在沙箱 / 无网络环境构建、最小权限与只读凭据、registry / 域名 / 镜像仓库允许列表、SBOM 登记、定期复审。
   - 需要进一步验证（例如在隔离环境观察安装脚本行为）时，写明隔离条件与批准人，不要直接安装。

7. **记录、登记与复审触发**
   - 输出 intake 记录（模板见 [`references/provenance-license.md`](references/provenance-license.md)）：对象、精确版本 / digest、来源、证据引用、检查项与结论、约束、批准人、日期。
   - 写入组织允许的 SBOM / 依赖登记（若有）；没有就以 Markdown 记录为准。
   - 复审触发：版本升级、维护者或所有者变更、新增安装脚本或原生依赖、来源或镜像 tag 变化、许可变化、出现安全公告。

## Evidence and Uncertainty

- 每条结论附来源：registry 元数据（包名、发布者、版本、发布时间）、哈希、LICENSE 文件、仓库 `file:line`，或你实际查看过的文件与字段。
- 严格区分：`已确认（证据: …）` 必须有可定位的元数据 / 文件 / 哈希；`假设（待验证）` 是基于命名或生态的推断；`UNVERIFIED` 是尝试后无法证实或无法访问；`UNABLE TO CITE` 是想写但没有来源。
- 不凭「star 多」「大厂出品」「看起来很正规」下结论；只记录可核验的字段。
- 不编造 CVE、安全公告、哈希、维护者或发布历史；安全公告只写能给出处的，并链接官方页面。

## Verification

- [ ] intake 记录写清了对象、精确版本 / digest、目标环境、能力与数据接触面、批准人。
- [ ] 名称 / 命名空间 / 来源一致性、维护者与发布时间线、锁文件与哈希、安装期脚本、许可五项都有明确结论（或 `UNVERIFIED`）。
- [ ] 没有执行任何安装脚本或未知制品；需要隔离验证的已写明隔离条件与批准人。
- [ ] 结论是四档之一，并附带可执行的约束与复审触发条件。
- [ ] 记录不含真实凭据、私有 token 或客户数据。

## 可执行检查（离线脚本）

[`scripts/check_artifacts.py`](scripts/check_artifacts.py) 是本 skill 自带的只读、离线检查脚本：只扫描本地 Dockerfile / package.json / requirements*.txt，不拉取镜像、不运行包管理器、不修改输入。

```bash
python skills/supply-chain-intake-review/scripts/check_artifacts.py --path ./project
python skills/supply-chain-intake-review/scripts/check_artifacts.py --path Dockerfile --json --fail-on high
```

- 退出码：`0` 正常（没有候选达到 `--fail-on`，默认 `none`）；`1` 存在达到阈值的候选；`2` 用法错误、解析失败或没有可识别构建产物。
- `--list-rules` 打印全部规则与默认级别；`--json` 输出机器可读结果。
- 输出只是**启发式候选**（未固定版本在有 lockfile 时风险不同），必须结合 lockfile、来源与许可人工确认；单元测试 `tests/test_check_artifacts.py` 在仓库夹具上离线实跑通过，**未对真实上游包实跑**。

## References

- [`references/intake-checklist.md`](references/intake-checklist.md) — 按制品类型（包 / 镜像 / 模型 / 数据集 / CI 与扩展）的检查项、证据来源与 `UNVERIFIED` 写法。
- [`references/provenance-license.md`](references/provenance-license.md) — 来源核验信号、许可兼容性判断、四档准入结论与 intake 记录模板。

外部参考（只做概念映射，以最新版本为准）：

- SLSA — <https://slsa.dev/>
- Sigstore — <https://www.sigstore.dev/>
- OpenSSF Scorecard — <https://openssf.org/projects/scorecard/>
- SPDX License List — <https://spdx.org/licenses/>
- CycloneDX SBOM — <https://cyclonedx.org/>

## 维护信息

- 可执行层：`scripts/check_artifacts.py` 自研离线只读脚本；单元测试 `tests/test_check_artifacts.py` 在仓库夹具上实跑通过，**未对真实上游包实跑**；下列验证状态针对方法论本身。
- 职责：通用轨道（与 Suncrow 无关）；任何 agent、任何环境均可使用。
- 验证状态：方法论与清单为自研，**未做实验验证**，也无上游文本复制；外部项目只作概念映射并链接官方页面。
- 上游来源：选题方向参考 A / B（仅思路，reference only, no text copied）；正文与 references 均为自有措辞。
