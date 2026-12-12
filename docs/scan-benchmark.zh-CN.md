# 扫描节点性能基准

该脚本用于在 Kali/Compose 扫描节点上复测子域与端口引擎，不参与 CI，也不会自动选择或扫描任何目标。

## 安全边界

- 必须显式传入 `--i-authorize-target`，否则脚本拒绝执行。
- `--target` 只接受主机名、域名、IP、CIDR 或 URL 中常见的安全字符。
- 只对你有明确书面授权的系统运行。
- 不保存扫描结果，只输出耗时、退出码和结果行数。
- 默认重复 3 次；建议同时记录节点 CPU、内存和网络条件。

## 命令

```bash
# 被动子域发现
./scripts/benchmark-scan-node.sh \
  --engine subfinder --target example.com --repeat 3 --i-authorize-target

# 20k 字典的 DNS 暴力枚举
./scripts/benchmark-scan-node.sh \
  --engine dnsx --target example.com \
  --wordlist /opt/suncrow/wordlists/subdomains-top20k.txt \
  --repeat 3 --i-authorize-target

# Top 1000 端口
./scripts/benchmark-scan-node.sh \
  --engine naabu --target 192.0.2.10 --ports top:1000 \
  --repeat 3 --i-authorize-target

# 全端口
./scripts/benchmark-scan-node.sh \
  --engine naabu --target 192.0.2.10 --ports full \
  --repeat 1 --i-authorize-target

# rustscan 可选高速 TCP 端口发现（raw SYN，仅 IPv4）
./scripts/benchmark-scan-node.sh \
  --engine rustscan --target 192.0.2.10 --ports top:1000 \
  --repeat 3 --i-authorize-target

# rustscan 全端口
./scripts/benchmark-scan-node.sh \
  --engine rustscan --target 192.0.2.10 --ports full \
  --repeat 1 --i-authorize-target
```

输出示例：

```json
{"engine":"naabu","target":"192.0.2.10","run":1,"repeat":3,"elapsed_ms":18420,"exit_code":0,"results":4}
```

## 判读方式

- 先跑一次预热，再取后续重复运行的中位数。
- 子域规模分别用 1k、20k、100k 字典；端口分别用 top:1000 和 full。
- 结果数只用于判断任务是否正常完成，不能单独用于判断发现质量。
- `rustscan` 已作为可选端口引擎接入，但默认链路仍是 `naabu`。两者应在相同授权目标、
  相同资源规格下比较；rustscan 使用 raw SYN，benchmark 会在扫描节点内再起一个仅带
  `NET_RAW` 的引擎容器，和正式作业的权限边界一致。
- rustscan benchmark 默认使用本地镜像 `suncrow-scan-engine:local`；远程节点或镜像名
  不同时用 `--image <repo:tag>` 覆盖。
- `ksubdomain` 暂未接入：上游依赖 libpcap/cgo，当前 `CGO_ENABLED=0` 的节点构建无法编译，
  且没有 linux/arm64 发布件。只有解决跨架构分发后才值得做同口径 benchmark。
- 如果 Docker 主机启用了 Clash/Mihomo 等 TUN fake-IP（常见为 `198.18.0.0/15`），
  端口扫描可能被代理层拦截，出现“所有端口都开放”或目标 IP 变成 `198.18.x.x` 的假象。
  这属于主机网络环境问题；请给扫描流量配置直连/绕过规则，或在关闭 TUN 的网络中复测。

## 本地 smoke test

部署后可在 Kali 上对扫描节点自身回环地址做无害冒烟：

```bash
./scripts/benchmark-scan-node.sh \
  --engine naabu --target 127.0.0.1 --ports top:100 --repeat 1 --i-authorize-target
```
