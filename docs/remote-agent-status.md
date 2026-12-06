# 内网代理落地状态（2026-12-06）

本稿已进入实施，当前完成的是第一个可编译、可审计的纵向切片，**不包含**
可用的 agent 隧道数据面。

- 已落地：`0042_remote_runners.sql`、`0043_company_authorizations.sql`、
  `0044_runner_company_binding.sql`；`runners` 节点注册/批准/拒绝/排水/吊销/审计
  API；`/proxy/nodes` 与 `/proxy/coverage` 两个页面；节点筛选/URL 状态、访问审计
  Tab；`db` 生命周期测试（需要真实 PostgreSQL 才能执行）。
- 尚未落地：enrollment token 下发、`/v1/agent/enroll`、mTLS link、心跳、
  `approved → online`、安装命令展示、tunnel proxy 流、SOCKS5/HTTP CONNECT、
  真实 reachability 探测、公司授权 CRUD、任务 preflight、公司级 RBAC。
- 当前 UI 中的 `active_proxy_streams` 恒为 0，覆盖矩阵在授权已登记但无
  reachability 数据时显示为“未验证”，不会伪造“已覆盖”或“缺口”数字。

术语：**扫描节点**是扫描能力已有的执行器，和代理节点是不同生命周期；侧边栏用短标签
“节点”，页面标题和正文仍写“扫描节点”。
