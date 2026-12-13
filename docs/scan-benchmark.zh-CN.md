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

# 本地合成 DNS 基准（dnsmasq 仅监听 127.0.0.1，不访问外部目标）
./scripts/benchmark-scan-node.sh \
  --engine dnsx --target bench.test \
  --wordlist /tmp/suncrow-bench-dns-100000.txt \
  --resolver 127.0.0.1:15353 --label dnsx-100000 \
  --repeat 3 --i-authorize-target

# 一键复现 1k/20k/100k DNS 与 top:1000/full 端口基准
./scripts/benchmark-scan-scale.sh --suite all --repeat 3
```

输出示例：

```json
{"label":"naabu-top1000","engine":"naabu","target":"127.0.0.1","run":1,"repeat":3,"elapsed_ms":3032,"exit_code":0,"results":1,"input_entries":1000,"entries_per_second":329.82}
```

## 判读方式

- 先跑一次预热，再取后续重复运行的中位数。
- 子域规模分别用 1k、20k、100k 字典；端口分别用 top:1000 和 full。
- 结果数只用于判断任务是否正常完成，不能单独用于判断发现质量。
- `input_entries` 是本次输入规模：DNS 为字典行数，端口为端口数；`entries_per_second`
  按输入规模计算吞吐，便于横向比较不同字典和端口范围。
- `results` 的含义随引擎不同：`naabu` 为发现的开放端口行数，`rustscan` 为 greppable
  模式下每主机一行的结果数，不能直接当作开放端口数。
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

## 本地大规模基线

`scripts/benchmark-scan-scale.sh` 会启动一个仅监听 `127.0.0.1` 的临时 `dnsmasq`，
以合成域名 `bench.test` 解析到回环地址，因此整个过程不选择、不扫描任何外部目标。
端口场景同样只扫描 `127.0.0.1`。脚本会输出环境信息、原始样本和中位数汇总。

```bash
# 只跑 DNS
./scripts/benchmark-scan-scale.sh --suite dns --dns-sizes 1000,20000,100000 --repeat 3

# 只跑端口
./scripts/benchmark-scan-scale.sh --suite ports \
  --port-engines naabu,rustscan --port-modes top:1000,full --repeat 3

# 保留原始 JSONL，便于复算
./scripts/benchmark-scan-scale.sh --suite all --raw-output /tmp/suncrow-scan-scale.jsonl
```

2026-12-13 在 Kali 扫描节点（4 vCPU、7,908 MiB 内存、loopback、合成环境）上的基线：

| 场景 | 输入 | 中位耗时 | 中位吞吐 |
| --- | ---: | ---: | ---: |
| dnsx 1k | 1,000 | 74 ms | 13,513.51 条/秒 |
| dnsx 20k | 20,000 | 260 ms | 76,923.08 条/秒 |
| dnsx 100k | 100,000 | 1,098 ms | 91,074.68 条/秒 |
| naabu top-1000 | 1,000 | 3,032 ms | 329.82 端口/秒 |
| rustscan top-1000 | 1,000 | 3,272 ms | 305.62 端口/秒 |
| naabu full | 65,535 | 133,042 ms | 492.59 端口/秒 |
| rustscan full | 65,535 | 3,235 ms | 20,258.11 端口/秒 |

结论：

- DNS 吞吐随字典规模上升并趋于稳定，100k 合成解析约 1.1 秒完成。
- `rustscan full` 在本地 loopback 上比 `naabu` connect scan 快约 41 倍；但 `rustscan`
  仅支持 IPv4，仍保持操作员可选，不替换默认 `naabu` 链路。
- 这些数字只反映本地合成环境，不代表公网扫描速度；公网结果受 DNS、丢包、限速和目标
  防护影响，必须用相同授权目标与资源规格单独复测。
