# 可信扫描内容源

> 状态（2026-12-12）：`0107_scan_content_sources.sql`、`scan/content_source.go`、
> `/api/scan/content/sources` 与“内容库 → 可信内容源”面板已落地。
> 指纹和内置字典的发布前质量门禁见 `docs/scan-content-quality.zh-CN.md`。
>
> 边界：内容源只分发 **字典（wordlist）** 和 **Nuclei 模板包（nuclei_template）**。
> 不支持可执行插件、脚本、命令或任意文件类型，也不引入 ScopeSentry 的 project
> 抽象。内容源导入的条目与操作员手动上传的条目共用同一套 `scan_content` 存储、
> SHA-256、引用保护和内容库浏览。

## 1. 为什么需要签名内容源

手动上传适合一次性导入，但安全团队通常需要一个内部或社区维护的内容仓库，持续
分发字典和模板。直接从 URL 拉取 ZIP 会带来三个问题：

- 传输内容可能被替换；
- 仓库被入侵后可以悄悄污染扫描内容；
- 同一条目重新发布不同内容会让历史作业不可复现。

可信内容源用 **Ed25519 索引签名 + 每个包的 SHA-256** 解决这三个问题：

1. 管理员在 Suncrow 中配置索引 URL 和发布者公钥；
2. 同步时先验证索引签名，未签名或签名不匹配直接拒绝；
3. 再逐个下载包并校验索引中声明的 SHA-256；
4. 已导入的 `slug@version` 不允许更换 digest，必须发布新版本。

公钥是信任锚。Suncrow 不内置任何第三方发布者公钥，也不提供匿名公共市场。

## 2. 索引格式

索引是一个 JSON 文档，schema 固定为 `suncrow.scan-content-index/v1`：

```json
{
  "schema": "suncrow.scan-content-index/v1",
  "name": "Example internal content registry",
  "generated_at": "2026-12-12T08:00:00Z",
  "entries": [
    {
      "slug": "subdomains-balanced",
      "name": "Balanced subdomain wordlist",
      "kind": "wordlist",
      "version": "2026.12.1",
      "package_url": "https://content.example.com/subdomains-balanced-2026.12.1.zip",
      "package_sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
      "size_bytes": 262144,
      "license": "CC-BY-4.0",
      "source_url": "https://github.com/example/wordlists",
      "description": "20k subdomain labels, deduplicated and lowercased."
    },
    {
      "slug": "internal-nuclei",
      "name": "Internal nuclei templates",
      "kind": "nuclei_template",
      "version": "2026.12.1",
      "package_url": "https://content.example.com/internal-nuclei-2026.12.1.zip",
      "package_sha256": "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789",
      "size_bytes": 524288,
      "license": "Proprietary-Internal",
      "description": "Only templates approved for internal engagements."
    }
  ],
  "signature": "<base64 Ed25519 signature over the canonical JSON>",
  "key_id": "content-signing-2026"
}
```

字段约束：

| 字段 | 约束 |
| --- | --- |
| `schema` | 必须为 `suncrow.scan-content-index/v1` |
| `entries` | 1 到 256 条；`slug@version` 不得重复 |
| `slug` | 小写，仅允许字母、数字、`.`、`-`、`_`，最长 64 字节 |
| `name` | 必填，最长 160 字节 |
| `kind` | 仅 `wordlist` 或 `nuclei_template` |
| `version` | 必填，最长 64 字节 |
| `package_url` | 绝对 HTTPS URL，不允许凭据和 fragment；源开启“允许 HTTP”时才接受 HTTP |
| `package_sha256` | 64 位十六进制字符串 |
| `size_bytes` | 0 到 16 MiB |
| `license` | 必填，最长 120 字节；用于来源和许可证展示 |
| `source_url` | 可选，必须满足与 `package_url` 相同的 URL 规则 |
| `description` | 可选，最长 500 字节 |
| `signature` | Base64 编码的 64 字节 Ed25519 签名 |
| `key_id` | 可选，最长 64 字节，仅作发布者侧密钥标识，不参与验签 |

索引本身最大 4 MiB，单个包下载最大 16 MiB。

## 3. 规范化与签名规则

签名不是对原始文件字节签名，而是对**规范化后的 JSON**签名。发布端必须与
`scan/content_source.go` 的 `CanonicalJSON()` 生成完全一致的字节：

1. 清空 `signature` 和 `key_id`；
2. 去掉所有字符串首尾空白；
3. `slug` 转小写，`package_sha256` 转小写；
4. 条目按 `slug`、`version`、`package_sha256` 升序排序；
5. 使用 Go `encoding/json` 的默认字段顺序和转义规则序列化
   `ContentSourceIndex` 结构体；
6. 对得到的字节执行 Ed25519 签名，将 Base64 签名写入 `signature`。

因为第 5 步依赖结构体字段顺序和 Go 的 JSON 转义（例如 `<`、`>`、`&` 会被转义），
最稳妥的发布方式是用 Suncrow 自己的 `scan` 包生成索引，而不是用其他语言手工拼接。

### 3.1 发布者签名示例

```go
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

func main() {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}

	doc := scan.ContentSourceIndex{
		Schema:      scan.ContentSourceIndexSchema,
		Name:        "Example internal content registry",
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Entries: []scan.ContentSourceIndexEntry{
			{
				Slug:          "subdomains-balanced",
				Name:          "Balanced subdomain wordlist",
				Kind:          "wordlist",
				Version:       "2026.12.1",
				PackageURL:    "https://content.example.com/subdomains-balanced-2026.12.1.zip",
				PackageSHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
				SizeBytes:     262144,
				License:       "CC-BY-4.0",
				SourceURL:     "https://github.com/example/wordlists",
				Description:   "20k subdomain labels, deduplicated and lowercased.",
			},
		},
		KeyID: "content-signing-2026",
	}
	doc.Normalize()

	canonical, err := doc.CanonicalJSON()
	if err != nil {
		panic(err)
	}
	signature := ed25519.Sign(privateKey, canonical)
	doc.Signature = base64.StdEncoding.EncodeToString(signature)

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		panic(err)
	}
	if err := os.WriteFile("index.json", out, 0o644); err != nil {
		panic(err)
	}

	// 把这一行配置到 Suncrow 内容源的“Ed25519 public key (base64)”字段。
	fmt.Println(base64.StdEncoding.EncodeToString(publicKey))
}
```

注意：`CanonicalJSON()` 会清空 `key_id`，所以 `key_id` 只是无签名的辅助标识；
真正决定信任的是 Suncrow 中配置的公钥。轮换密钥时，先发布由新私钥签名的新索引，
再在 Suncrow 中更新公钥；旧索引会在公钥更新后验签失败，这是预期行为。

## 4. 包格式与导入限制

`package_url` 必须指向 ZIP：

- 最多 500 个文件条目；
- 单个文件解压后最多 2 MiB；
- 整包解压后最多 64 MiB；
- 忽略目录、`__MACOSX/`、隐藏文件和路径穿越条目；
- `wordlist` 只接收文本行；
- `nuclei_template` 只接收 `.yaml` / `.yml` 模板；
- 包名和版本会转成安全 token，导入条目按包名@版本做幂等。

同步结果会按条目记录：

- `imported`：至少创建了一条内容；
- `skipped`：内容已存在，没有新条目；
- `failed`：下载、digest、ZIP 或内容校验失败。

失败不会删除已导入内容；源上的 `last_error` 和每条 entry 的 `error` 会保留最近一次
错误，便于排查。

## 5. 网络安全与 SSRF 防护

- 默认只接受 HTTPS；
- 只有显式开启“允许 HTTP”的源才接受 HTTP，适合隔离内网仓库；
- 拒绝 URL 中的用户名/密码和 fragment；
- 重定向最多 3 次，且每次重定向都重新校验 scheme；
- 不读取代理环境变量，避免请求被意外转发；
- 默认拒绝 loopback、link-local、multicast 和云元数据地址；
- 如需访问本机内容仓库，运维显式设置
  `SUNCROW_CONTENT_SOURCE_ALLOW_LOCAL=1`，仅建议在受控开发/内网环境使用。

私网地址（例如 `10.0.0.0/8`）不会被一刀切拒绝，因为内部内容仓库是主要使用场景；
是否允许访问由部署网络和发布者公钥共同约束。

## 6. 管理入口与 API

界面：`内容库 → 可信内容源`。

可用操作：

- 新增、编辑、启用/停用、删除内容源；
- 手动同步；
- 查看每个来源的包列表、版本、状态、大小、许可证、SHA-256 和错误；
- 查看最近同步时间和最近错误。

API：

| 方法 | 路径 | 权限 |
| --- | --- | --- |
| `GET` | `/api/scan/content/sources` | Operate |
| `POST` | `/api/scan/content/sources` | SystemAdmin |
| `PATCH` | `/api/scan/content/sources/{id}` | SystemAdmin |
| `POST` | `/api/scan/content/sources/{id}/delete` | SystemAdmin |
| `POST` | `/api/scan/content/sources/{id}/sync` | SystemAdmin |
| `GET` | `/api/scan/content/sources/{id}/entries` | Operate |

删除内容源只停止后续同步，不删除已导入内容。需要清理内容时，仍在内容库中按引用
保护规则逐条删除。

## 7. 迁移与回滚

迁移：`db/migrations/0107_scan_content_sources.sql`。

新增表：

- `scan_content_sources`：索引 URL、公钥、HTTP/启用开关、同步状态和错误；
- `scan_content_source_entries`：每个包的版本、digest、许可证、来源、导入计数和错误。

回滚不会自动删除已导入的 `scan_content`。如果必须完全撤销该能力，先停用所有源，
再按需清理内容库；直接删除 `scan_content_sources` 不会影响既有内容，但会丢失来源
审计记录。

## 8. 内容质量门禁

`scripts/audit-scan-content.sh` 会运行指纹包与默认字典的发布前回归：

- 指纹：30 个正样本、30 个良性页、合成全量召回、锚点覆盖率、误报率和精确率门槛；
- 字典：可用率、唯一率、注释/空白/超长条目、DNS 标签和 ffuf 路径安全检查。

指标定义、当前基线和扩充样本的规则见 `docs/scan-content-quality.zh-CN.md`。
