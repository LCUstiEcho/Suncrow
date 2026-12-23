# CI/CD 管线安全评审检查表

用法：按 `SKILL.md` 第 1–2 步画出管线清单与信任边界，再逐节对照。ID 形如 `CICD-T1` 只是**本仓库自编的编号**，
不是任何平台或标准的条款。平台行为以官方文档与实测为准；静态结论写 `file:line`，行为验证只在**自建测试仓库**里用
`CANARY-<随机串>` 假 secret 进行，不经手真实密钥。

每行：**ID｜检查项｜看什么｜风险信号｜期望 / 修复｜证据**。

## 1. 触发器与信任边界（T）

| ID | 检查项 | 看什么 | 风险信号 | 期望 / 修复 | 证据 |
|:---|:---|:---|:---|:---|:---|
| CICD-T1 | 触发器清单 | `on:` / `rules:` 的全部事件；哪些能由外部贡献者、无权限评论者、外部服务触发 | 外部可触发的事件直接进入持有写令牌 / secret 的 job | 特权 job 只由受信事件（受保护分支 push、人工审批）触发 | workflow `file:line` |
| CICD-T2 | `pull_request_target` | 是否 checkout PR 头部 / 合并提交，是否运行 PR 里的脚本、构建文件、测试或 action | 在 base 上下文（有 secret、写令牌）执行不可信 PR 代码 | 只用它做只读元数据操作（打标签、评论）；不可信代码放到无 secret 的 `pull_request` 工作流 | 触发器原文 + checkout 的 `ref` |
| CICD-T3 | `workflow_run` 提权链 | 触发它的上游工作流是否可由 fork / 外部 PR 触发；是否下载上游制品并执行 / 解析 | 上游产出的制品被下游特权工作流直接信任执行（制品投毒） | 校验制品来源与内容、用环境审批门、限制上游触发者 | 两个 workflow 的原文与 `workflow_run` 配置 |
| CICD-T4 | 评论 / issue 触发 | `issue_comment`、`issues`、`pull_request_review_comment` 等是否执行评论者可控内容 | 任何能评论的人都能触发执行命令 / 打印 secret | 校验评论者权限（如 `author_association`）、限制命令白名单、加人工审批 | 触发器 + `if:` 条件 |
| CICD-T5 | `workflow_call` / reusable workflow | 调用方与被调方的 `permissions`、`secrets: inherit` 范围 | 被调方获得比调用方更多的权限或全部 secret | 显式声明最小 `permissions`；`secrets` 只传需要的 | 调用方与定义方 `file:line` |
| CICD-T6 | 分支 / 标签过滤 | `branches` / `paths` / `tags` 过滤是否可被绕过（如分支名模式过宽） | 不受信分支命中特权触发器 | 以受保护分支 / 环境为边界，不以命名约定为安全边界 | 触发器配置 |

## 2. 权限与令牌（P）

| ID | 检查项 | 看什么 | 风险信号 | 期望 / 修复 | 证据 |
|:---|:---|:---|:---|:---|:---|
| CICD-P1 | 默认权限 | workflow 顶层 `permissions:`（GitHub）；仓库 / 组织默认设置 | 未声明权限或使用 `write-all` | 顶层设为只读（如 `contents: read`），按 job 提权、给最小范围 | `file:line` |
| CICD-P2 | 高危作用域 | `contents: write`、`packages: write`、`actions: write`、`id-token: write`、`security-events: write` 等出现在哪些 job | 普通构建 job 持有写权限 | 写权限只在发布 / 部署 job，且经环境审批 | job 级 `permissions` |
| CICD-P3 | checkout 凭据残留 | `actions/checkout` 是否默认 `persist-credentials: true` | 令牌写入 `.git/config`，后续不可信步骤可读 / 可推 | 不需要后续 git 操作时 `persist-credentials: false` | checkout 配置 |
| CICD-P4 | PAT / 长期凭据 | 使用个人访问令牌、长期云密钥、ssh 部署密钥的地方 | 长期凭据存放在仓库 secret 里且权限过宽 | 改用 OIDC 短期身份或部署环境 + 受保护环境 | secret 名称与引用位置（不读值） |
| CICD-P5 | GitLab `CI_JOB_TOKEN` | job token 的 allowlist / 作用域设置 | 任意下游项目或第三方 include 可用 job token 访问其他项目 | 限定 job token 允许的项目与访问范围 | 项目设置导出 |
| CICD-P6 | 环境 / 环境保护 | GitHub environment 的必需审批人、分支限制；GitLab 受保护环境 | 生产部署环境无审批、允许所有分支 | 加必需评审、只允许受保护分支 / 标签部署 | 设置导出 |

## 3. 表达式与脚本注入（E）

| ID | 检查项 | 看什么 | 风险信号 | 期望 / 修复 | 证据 |
|:---|:---|:---|:---|:---|:---|
| CICD-E1 | `${{ }}` 直接插值进 `run:` | `${{ github.event.* }}`、`github.head_ref`、`github.event.pull_request.title/body`、`github.event.issue.*`、`github.event.commits.*`、`inputs.*` 是否直接写进 shell 脚本 | 攻击者可控文本（分支名、PR 标题、issue 正文、提交信息）被拼进 shell，形成表达式注入 | 通过 `env:` 传入并在脚本中以环境变量方式引用（正确加引号）；不对不可信文本做表达式求值 | `run:` 行号与表达式原文 |
| CICD-E2 | 输出变量注入 | 不可信输出被写入 `GITHUB_ENV` / `GITHUB_OUTPUT` / `GITHUB_PATH`，后续步骤使用 | 攻击者通过换行或 `key=value` 注入环境变量 / PATH | 校验输入、使用随机分隔符、不把不可信内容提升为环境 / PATH | 步骤原文 |
| CICD-E3 | 脚本中的引用方式 | `env` 值在 `run:` 里是否被正确引用；`eval`、`bash -c "$VAR"` | 变量未加引号、被当命令执行 | 加引号、避免 `eval`、用参数数组 | 脚本 `file:line` |
| CICD-E4 | 拉取请求里的依赖 / 构建脚本 | `npm install`、`pip install -e .`、`make test` 等是否在持有 secret / 写令牌的 job 中运行 PR 可改的文件 | 外部 PR 可修改安装脚本 / 构建文件并执行任意代码 | PR 验证与发布分离；PR job 只读、无 secret | 步骤原文 |
| CICD-E5 | 自托管 runner 上的表达式 | 同上，但 job 跑在持久化自托管 runner | 注入后果波及 runner 上的其他凭据与缓存 | 不在外部可触发的工作流使用自托管 runner；或使用临时隔离 runner | runner 配置 |

## 4. 第三方 action、include 与镜像（S）

| ID | 检查项 | 看什么 | 风险信号 | 期望 / 修复 | 证据 |
|:---|:---|:---|:---|:---|:---|
| CICD-S1 | action 引用形式 | `uses: owner/repo@ref` 是 tag / 分支还是完整提交 SHA | 可变 tag 可被上游（或抢注者）改写；`@main` 完全不受控 | 固定到完整提交 SHA，并由组织允许列表 / 更新机器人维护 | workflow `file:line` |
| CICD-S2 | 第三方 action 的来源与维护者 | 非官方 / 个人 fork / 名称近似官方（仿冒）的 action | 拼写近似、长期未维护、维护者变更 | 只用可信发布者；内部 fork 并固定 SHA；审查其 `action.yml` 与脚本 | action 仓库与版本 |
| CICD-S3 | 外部 include / 模板 | GitLab `include: remote/project/component`、远程脚本下载后执行 | 远程内容未固定版本、可被第三方改动 | 固定版本（SHA / digest）并审核；不执行 `curl \| bash` 类未固定内容 | include 原文 |
| CICD-S4 | 作业容器与镜像 | `container:` / `services:` / `image:` 的来源与引用 | 使用 `latest` 或不可信 registry | 固定 digest；来源受控 | 镜像引用 |
| CICD-S5 | 依赖拉取完整性 | lockfile、registry 来源、是否允许安装未锁定依赖 | 发布 job 未锁版本、可被依赖混淆 | 锁文件 + 完整性校验 + 允许源 | lockfile / 命令 |

## 5. Secrets 与身份联邦（C）

| ID | 检查项 | 看什么 | 风险信号 | 期望 / 修复 | 证据 |
|:---|:---|:---|:---|:---|:---|
| CICD-C1 | secret 作用域 | repository / environment / organization secret 层级；哪些 job 能引用 | 生产 secret 在无保护的环境或所有 job 可用 | 生产 secret 放受保护 environment，只在部署 job 引用 | secret 名称与引用位置 |
| CICD-C2 | secret 泄露到日志 | `echo`、调试开关、错误输出、`set -x`、把 secret 传给不可信脚本 | 日志 / 产物 / 缓存里出现 secret（用假 secret 在测试仓库验证） | 不在日志打印；用平台掩码；不对不可信代码暴露 secret | 静态 + 测试仓库 canary 观察 |
| CICD-C3 | OIDC 信任条件 | 云角色 / 工作负载身份的联邦信任策略：`sub` 是否限定仓库、分支 / 标签 / 环境；`aud` 是否校验 | `repo:org/*` 通配、任意分支可代入生产角色、无条件信任 | 条件精确到仓库 + 受保护分支 / 环境，并校验 `aud` | 云端信任策略原文 |
| CICD-C4 | `id-token: write` 的授予面 | 哪些 job 有该权限 | 普通构建 / PR job 也能换取云身份 | 仅部署 / 发布 job 授予 | job 级 `permissions:` |
| CICD-C5 | 部署密钥与回调令牌 | deploy key、webhook secret、registry token 的权限 | 写权限过大、多处复用 | 一钥一用、最小权限、可轮换 | 配置导出 |

## 6. Runner、容器与网络（R）

| ID | 检查项 | 看什么 | 风险信号 | 期望 / 修复 | 证据 |
|:---|:---|:---|:---|:---|:---|
| CICD-R1 | 自托管 / 共享 runner | 哪些工作流使用自托管或共享 runner；runner 组可见范围 | 公共仓库 / 外部 PR 可把代码跑到持久化 runner 上 | 外部可触发的仓库用托管或临时（ephemeral）runner；runner 组只对受信仓库开放 | runner 配置 |
| CICD-R2 | runner 隔离与复用 | 是否每次作业新建环境；磁盘 / 缓存 / 凭据是否在作业间残留 | 上一个作业的凭据或文件被下一个作业读取 | 临时 runner；按信任边界分组；不在 runner 上放长期凭据 | runner 说明 / 实测（仅测试环境） |
| CICD-R3 | 特权容器与 docker socket | `docker run --privileged`、挂载 `/var/run/docker.sock`、`container.options` | 作业逃逸到宿主机或共享 daemon | 不挂 socket、禁用 privileged；需要容器时用隔离的 daemon（如 rootless / DinD 限制） | 步骤原文 |
| CICD-R4 | 出网与回调 | 作业是否有不受限出网；secrets 可被 POST 到外部 | 不可信步骤能把数据发到任意外部地址（测试仓库用自建 listener 验证） | 出网代理 / allowlist；外部可触发 job 不给 secret | 步骤与网络配置 |
| CICD-R5 | 运行器上的其他工作负载 | 自托管 runner 是否与生产 / 内部服务同主机或同网络 | 一次注入波及内网 | 专用隔离主机 / 网段；最小权限 | 环境说明 |

## 7. 制品、缓存与部署（A）

| ID | 检查项 | 看什么 | 风险信号 | 期望 / 修复 | 证据 |
|:---|:---|:---|:---|:---|:---|
| CICD-A1 | 制品在信任边界间流动 | `upload-artifact` / `download-artifact`、GitLab `artifacts:` 是否把低信任上下文的产物交给高信任任务 | PR 产物被特权 `workflow_run` 下载并执行 / 解析（制品投毒） | 不信任上游产物；校验签名 / 摘要与来源；特权任务不直接执行下载内容 | 两个 workflow 原文 |
| CICD-A2 | 缓存投毒 | `actions/cache` / GitLab `cache:` 的键是否可被低信任上下文写入、被高信任上下文复用（如发布 job 恢复 PR 可影响的键） | 不可信分支写入的缓存被默认分支 / 发布任务恢复 | 按信任边界隔离缓存键；发布任务不复用 PR 可写缓存；缓存内容不当作可信输入 | 缓存键与恢复逻辑 |
| CICD-A3 | 发布 / 部署任务的前置门 | 部署 job 是否依赖人工审批、受保护分支、通过测试与制品完整性校验 | 任意 push / PR 可触发生产部署 | 受保护环境 + 必需评审 + 只允许受保护引用部署 | 环境与 job 配置 |
| CICD-A4 | 制品与构建产物签名 | 发布物是否有来源证明 / 签名（如 SLSA、Sigstore 等，若适用） | 无法追溯产物来源，易被掉包 | 生成并验证来源证明；校验和公布 | 配置与发布流程 |
| CICD-A5 | 部署脚本凭据 | 部署步骤引用的云 / 集群凭据权限 | 用管理员级长期凭据部署 | 用 OIDC 换短期身份，角色权限最小化 | 部署 job 原文 |

## 8. GitLab CI 对照项（GL）

| ID | 检查项 | 看什么 | 期望 / 修复 |
|:---|:---|:---|:---|
| CICD-GL1 | 变量保护 | `masked` 与 `protected` 变量；仅在受保护分支 / 标签上可用 | 生产变量设为 protected + masked |
| CICD-GL2 | 合并请求管线来源 | fork MR 管线是否可获得受保护变量、是否跑在受保护 runner 上 | 外部 MR 管线不暴露受保护变量；不在受保护 runner 上跑不可信代码 |
| CICD-GL3 | 受保护分支 / 环境 | `only/except` 或 `rules:` 是否让非受保护引用触发部署 | 部署 job 限定受保护引用与受保护环境 |
| CICD-GL4 | Runner 的 protected 标记 | 受保护 runner 是否确实只接受保护分支的 job | 核对 runner 设置与项目开关 |
| CICD-GL5 | `include` 与组件 | 远程 / 项目 / 组件 include 是否固定版本、来源可信 | 固定版本 / SHA 并审核；外部不可信 include 移除 |
| CICD-GL6 | OIDC `id_tokens` | `id_tokens:` 的 `aud` 与云侧信任条件的 `sub` 是否过宽 | 限定仓库、受保护引用 / 环境、受众 |
| CICD-GL7 | 手工作业与审批 | `when: manual` 部署 job 是否有权限控制 | 受保护环境 + 有权限的触发人 |

## 9. 矩阵与发现模板

```markdown
| ID | 管线 / 文件:行 | 触发场景 | 检查项 | 期望行为 | 验证方式（静态 / 测试仓库 canary） | 观察结果 | 结论（已确认 / 假设 / UNVERIFIED） | 证据 |
|:---|:---|:---|:---|:---|:---|:---|:---|:---|
| CICD-T2 | .github/workflows/label.yml:12-30 | fork PR 触发 pull_request_target | 是否 checkout 并运行 PR 代码 | 不执行不可信代码 | 静态 | checkout 指向 PR 头部并执行脚本 | 已确认（证据: [E1]） | [E1] 文件行号 + 片段 |
```

```markdown
### FIND-<n> <一句话标题>

- 检查项：CICD-<T|P|E|S|C|R|A|GL><n>
- 状态：已确认（证据: [E1]） / 假设（待验证） / UNVERIFIED
- 严重度与依据：<已证明的影响 + 前置条件：外部贡献者 / 需审批 / 仅测试仓库>
- 位置：<仓库 + workflow 文件 + 行号>
- 根因：<触发器选错 / 表达式插值 / 权限过宽 / action 未固定 / OIDC 条件过宽 …>
- 无害验证：<静态原文，或测试仓库运行 id + 假 secret canary 观察结果>
- 修复补丁：<逐项字段修改或 diff>
- 回归：<复核清单项 / 建议加的 CI lint>
```

## 10. 执行注意

- 只读设置与文件时不做任何修改；行为验证只在自建测试仓库、只用假 secret，结束后清理分支 / PR / 缓存 / 制品。
- 不要在本组织真实仓库里用真实 secret 做「能不能打印」的验证，也不要向第三方仓库发测试 PR。
- 平台默认行为（fork PR 的令牌与 secret 规则、默认权限）以官方文档为准；不确定时写 `假设（待验证）` 并列出需核对的设置页。
