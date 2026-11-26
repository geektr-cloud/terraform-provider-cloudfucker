# Cloudfucker 设计契约

## 目标

Cloudfucker 是 OpenTofu provider，用 functions 构造 Cloudflare API Token 的 `permission_groups` 与 `resources`，并用 functions/data sources 提供 Cloudflare 公共 IP 网段。它不创建或修改 Cloudflare token，仍由官方 provider 管理 token 生命周期。

保持项目声明的 OpenTofu >= 1.11 支持，删除 bootstrap `add` function。

## 公开接口

### Permission Group functions

```hcl
provider::cloudfucker::permission_groups(scope, names)
provider::cloudfucker::account_permission_groups(account_id, scope, names)
```

- `scope`: string，只接受完整的 `com.cloudflare.api.*` 或 `com.cloudflare.edge.*` 标识，不提供简写。
- `names`: list(string)，按 Cloudflare 返回的 name 做大小写敏感的精确匹配。
- `account_permission_groups` 额外接收非空 `account_id`。
- 返回 `list(object({ id = string }))`，顺序与 `names` 一致，可直接 `concat`。
- `permission_groups` 读取 `user/tokens/permission_groups`；`account_permission_groups` 读取 `accounts/{account_id}/tokens/permission_groups`。
- 每次调用获取对应完整权限目录，在本地同时按 `scopes` 包含关系和 name 过滤。一次 API 结果可被不同 scope/name 的后续调用复用。
- 缺失匹配、同一 scope 下同名多项、重复输入 name、空 name 都报错；不静默跳过或猜测。
- 空 `names` 返回空列表且不发起权限目录请求，但参数类型、null/unknown 和 scope 仍先校验。

结果可同时用于 `cloudflare_api_token` 与 `cloudflare_account_token` 的 `policies[*].permission_groups`。

### Resource Map functions

```hcl
provider::cloudfucker::resources(keys)
provider::cloudfucker::resources_with_values(values)
```

- `resources(keys: list(string))` 返回 `map(string)`，每个 value 都是 `"*"`。
- `resources_with_values(values: map(string))` 返回规范化后的 `map(string)`，value 原样透传但拒绝空字符串。
- key 只接受完整的 `com.cloudflare.api.*` 或 `com.cloudflare.edge.*` 标识；不添加、删除或替换前缀，不硬编码 account/zone/scope 枚举。后缀不得为空，不得含空白或控制字符，不得有空的点分段；除这些约束外不限制字符集合，由 JSON 编码负责转义。
- `resources` 拒绝空 key 和重复 key；空列表返回非 nil 空 map。`resources_with_values` 的空 map 同样有效。
- 返回值通过 `jsonencode(...)` 赋给官方 token resource 的 `resources` 字段。
- Cloudflare 另支持嵌套 `map[string]map[string]string`，但公开资料未说明其通用业务语义；本期不抽象，调用方可直接使用原生 `jsonencode`。

### Cloudflare IP Ranges

```hcl
provider::cloudfucker::ipv4_cidrs()
provider::cloudfucker::ipv6_cidrs()

data "cloudfucker_ipv4_cidrs" "current" {}
data "cloudfucker_ipv6_cidrs" "current" {}
```

- functions 无参数，返回 `list(string)`。
- data sources 无输入，只有 computed `cidrs: list(string)`。
- 分别读取 `https://www.cloudflare.com/ips-v4` 与 `https://www.cloudflare.com/ips-v6`，不发送 Cloudflare 凭据。
- 按行解析，忽略空行；使用 `netip.ParsePrefix` 校验并检查地址族，保留服务端顺序与原始 CIDR 文本。空结果、非法 CIDR、错误地址族均报错。

## Provider 配置与凭据

复刻 Cloudflare 官方 provider v5.29.0 的六个配置字段及其逐字段「配置值优先，环境变量兜底」行为：

| 配置字段 | 环境变量 | 约束 |
| --- | --- | --- |
| `api_token` | `CLOUDFLARE_API_TOKEN` | Sensitive，官方格式校验 |
| `api_key` | `CLOUDFLARE_API_KEY` | Sensitive，官方格式校验，要求 email |
| `email` | `CLOUDFLARE_EMAIL` | 与 API key 配套 |
| `api_user_service_key` | `CLOUDFLARE_API_USER_SERVICE_KEY` | Sensitive |
| `base_url` | `CLOUDFLARE_BASE_URL` | API endpoint 覆盖 |
| `user_agent_operator_suffix` | `CLOUDFLARE_USER_AGENT_OPERATOR_SUFFIX` | User-Agent 后缀 |

按用户决定完全照抄官方冲突行为：不额外增加多种认证方式互斥校验。API key/email、user service key 和 bearer token 的 HTTP header 语义与官方一致。敏感值不进入日志或 diagnostics。

`Configure` 不执行网络请求。共享状态属于 provider 实例；functions 在 `Configure` 前运行时，可从同一环境变量来源懒初始化。真实 OpenTofu 验收确认 `validate` 会在 `Configure` 前求值 functions，因此权限函数需要提前可用时（尤其是单独执行 `validate`）必须设置对应环境变量；只写 HCL 凭据不能保证该阶段可用。配置变化时不得复用旧凭据对应的缓存。

## 缓存与并发

- 所有缓存与 singleflight group 都放在 provider 实例，不使用 package-level 可变状态。
- 权限目录按 API base URL、凭据身份摘要、用户/账户目录类型和 account ID 分 key；token 本身不出现在 key、日志或错误中。
- CIDR 按地址族分 key，与凭据无关。
- 同一 key 的并发 miss 用 `golang.org/x/sync/singleflight` 合并；共享请求不受 leader 调用方取消影响（使用 `context.WithoutCancel`，底层仍有有限 timeout），每个调用方独立响应自身 ctx 取消；不同 key 可并行。
- 仅缓存完整且校验成功的响应；错误、部分结果和取消不缓存。
- 缓存直到 provider 进程退出，无 TTL，不承诺跨 CLI 进程去重或写后失效。
- 缓存的 slice/map 返回副本，避免调用方修改共享数据。
- 所有外部请求传递 context，并设置有限超时、响应大小上限和禁止跨主机重定向泄露凭据。

## 错误与边界

- 用户参数问题使用带 argument index 的 function error；transport、API status、响应契约和缺失配置使用 provider function error。
- null 与 unknown 分开诊断；null/unknown collection 元素明确报错，不触发 framework conversion panic。
- API envelope 必须包含非 null `success=true`；API 非 2xx、非法 JSON、缺少 `success`/`result`、条目缺 id/name/scopes、请求被取消均失败。
- diagnostics 不包含 token、请求体、响应 body 或服务端 reason phrase，只保留安全的操作、数字状态码和标识信息。
- data source 结果会进入 state；functions 返回值也可能进入 plan/state。它们仅返回公开权限元数据、资源 ID 和公共 CIDR，不返回凭据。

## 调研依据

- 官方 provider 本地版本：v5.29.0，commit `8e7a366035f75193ac78ef5b0470dac41add9efb`。
- 官方 provider 当前账户 token 资源名为 `cloudflare_account_token`；user/account token 的 policy、permission group 和 resources 模型一致。
- 真实账户权限目录返回 436 项、12 种 scope，包括 `com.cloudflare.api.*` 和 `com.cloudflare.edge.*`，且 scope 可为多值；因此不能使用官方 SDK/provider 中过时的四值 scope 枚举，也不能安全地统一补 `com.cloudflare.api.`。
- Cloudflare OpenAPI 与 cloudflare-go 将 resources leaf value 建模为任意 string，不是封闭枚举。官方示例和实测只出现 `"*"`，所以提供简单默认接口和逐项自定义接口。
- 用户级权限目录用所给受限 token 实测返回 403；账户级目录返回 200。因此账户函数必须独立验收，不能用 user 函数代替。

## 验证

1. 纯单元测试覆盖参数、完整前缀、匹配顺序、重复/缺失/歧义、resources 默认值与自定义值、CIDR 解析。
2. `httptest` 覆盖 user/account 路径、认证头、API envelope、错误脱敏、缓存命中、失败重试、并发 singleflight 和 provider 实例隔离。
3. 真实 OpenTofu e2e 使用本地 fake API 验证 functions、concat/jsonencode、data source protocol、plan/apply/output 与二次 apply 无 diff；公共 CIDR 的网络解析用 hermetic 测试，不让常规 CI 依赖外网。
4. 使用 `.env` 中受限 token 做只读账户权限目录验收；不创建、更新或删除 token，不输出 token/account 清单。
5. 运行 `gofmt`、`go test ./...`、`go test -race -short ./...`、`go vet ./...`、`go build ./...`、`go mod verify`、tools module verify、`make generate` 及生成物 diff 检查。
6. 更新 README、examples、生成 docs 与 CONTEXT.md，移除所有 add 遗留。
