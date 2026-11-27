# Cloudfucker 设计契约

## 目标

Cloudfucker 是 OpenTofu provider，用 provider functions 构造 Cloudflare API Token 的 `permission_groups` 与 `resources`，并用 functions/data source 提供 Cloudflare 公共 IP 网段。它不创建或修改 Cloudflare token，仍由官方 `cloudflare` provider 管理 token 生命周期。

Cloudfucker 自身没有 provider 配置、凭据、base URL、User-Agent 覆盖或 Cloudflare API client。权限目录由官方 `cloudflare` provider 的 data source 获取；Cloudfucker 只对传入的目录对象做纯函数解析。这一分工记录在 [`docs/adr/0002-delegate-permission-catalog-to-official-data-source.md`](docs/adr/0002-delegate-permission-catalog-to-official-data-source.md)。

保持项目声明的 OpenTofu >= 1.11 支持，不注册 bootstrap `add` function。

## 公开接口

注册 5 个 function 和 1 个 data source。

### Permission Group function

```hcl
provider::cloudfucker::permission_groups(catalog, requests)
```

- `catalog`: 整个权限目录 data source 对象，例如 `data.cloudflare_api_token_permission_groups_list.all` 或 `data.cloudflare_account_api_token_permission_groups_list.all`；也接受任何具有兼容 `result` 集合的对象。`result` 与条目的 `scopes` 可以是 list、set 或 tuple，覆盖 HCL 列表字面量和 `jsondecode(...)`。函数只读取 `result`，忽略对象和条目上的其他属性。
- `requests`: `map(list(string))`，key 是完整 scope，value 是该 scope 下请求的权限名称。
- `scope` key 只接受完整的 `com.cloudflare.api.*` 或 `com.cloudflare.edge.*` 标识，不提供简写，见 [`docs/adr/0001-require-complete-cloudflare-identifiers.md`](docs/adr/0001-require-complete-cloudflare-identifiers.md)。
- 名称按 Cloudflare 返回的 `name` 做大小写敏感的精确匹配；候选条目必须在其 `scopes` 中包含对应 scope。
- 返回 `list(object({ id = string }))`。scope 按排序后的顺序处理，同一 scope 内名称保持请求顺序，结果可直接赋给 Token policy。
- 缺失名称、同一 scope 下同名多项、同一 scope 内重复输入名称、空名称、null 值和非法 scope key 都报错；不静默跳过或猜测。
- 空 `requests` map 返回空列表；某个 scope 的空名称列表只为该 scope 产生 0 项，不影响其他 scope。
- `catalog`、`result`、实际消费的条目字段（`id` / `name` / `scopes`）或 `requests` 中存在 unknown 值时返回 unknown list；OpenTofu 在依赖就绪后重新求值。被忽略的 `category`、`is_selectable` 和顶层字段 unknown 不影响结果。
- `catalog` 或 `requests` 为 null 时由 OpenTofu 以 invalid function argument 拒绝，不进入函数体，也不产生 null 结果。

结果可用于 `cloudflare_api_token` 与 `cloudflare_account_token` 的 `policies[*].permission_groups`。两个官方 data source 的对象结构相同，因此不需要单独的账户函数。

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

data "cloudfucker_cidrs" "current" {}
```

- functions 无参数，返回 `list(string)`。
- 唯一 data source 无输入，只有 computed `ipv4: list(string)` 与 `ipv6: list(string)`。
- 分别读取 `https://www.cloudflare.com/ips-v4` 与 `https://www.cloudflare.com/ips-v6`，不发送 Cloudflare 凭据，不需要登录。
- 按行解析，忽略空行；使用 `netip.ParsePrefix` 校验并检查地址族，保留服务端顺序与原始 CIDR 文本。空结果、非法 CIDR、错误地址族均报错。
- data source 只有在两个地址族都读取成功后才写入 state，避免部分结果。

## Provider 配置

Provider schema 为空，没有可配置字段：

- 不接收 `api_token`、`api_key`、`email`、`api_user_service_key`、`base_url` 或 `user_agent_operator_suffix`。
- 不读取 `CLOUDFLARE_*` 环境变量。
- `Configure` 不读取配置，不发起网络请求，只安装 provider 实例级的公共 CIDR runtime。
- 权限函数的凭据和 API 请求由官方 data source 负责；Cloudfucker 不持有凭据，因此不存在凭据优先级、认证方式冲突或 `validate` 阶段凭据未配置的问题。
- 权限函数在 `validate` 阶段可能收到 unknown catalog/result，此时按 unknown 传播，不报错、不编造结果。公共 CIDR 的 functions 和 data source 不依赖凭据，也不受这一生命周期影响。

## 缓存与并发

- 只有公共 CIDR 缓存；权限函数是纯函数，没有权限目录缓存，也没有权限 API client。
- 所有缓存与 singleflight group 都放在 provider 实例，不使用 package-level 可变状态。
- CIDR 按地址族分 key，与凭据无关。
- 同一 key 的并发 miss 用 `golang.org/x/sync/singleflight` 合并；共享请求不受 leader 调用方取消影响（使用 `context.WithoutCancel`，底层仍有有限 timeout），每个调用方独立响应自身 ctx 取消；不同 key 可并行。
- 仅缓存完整且校验成功的响应；错误、部分结果和取消不缓存。
- 缓存直到 provider 进程退出，无 TTL，不承诺跨 CLI 进程去重。
- 缓存的 slice 返回副本，避免调用方修改共享数据。
- 公共 CIDR 请求传递 context，设置有限超时、响应大小上限，并拒绝重定向。

## 错误与边界

- 权限函数和 resource map 函数的用户参数问题使用带 argument index 的 function error。
- null 与 unknown 分开处理：权限函数和 resource map 函数的参数 `AllowNullValue` 为 false，null 由 OpenTofu 作为 invalid function argument 拒绝，不进入函数体；`AllowUnknownValues` 保持 true。权限函数的 dynamic catalog、`result` 和 `requests` 中的 unknown 传播为 unknown 返回值；resource map 函数要求参数已知，unknown 返回带 argument index 的错误。实现显式识别 list、set、tuple 集合元素，不触发 framework conversion panic。
- 公共 CIDR 的 transport、HTTP status、响应契约错误使用 provider function error 或 data source diagnostic；diagnostics 只保留安全描述，不包含凭据或响应 body。
- data source 结果会进入 state；functions 返回值也可能进入 plan/state。它们仅返回公开权限元数据、资源 key 和公共 CIDR。

## 调研依据

- 官方 `cloudflare` provider 提供 `cloudflare_api_token_permission_groups_list` 与 `cloudflare_account_api_token_permission_groups_list` data source。二者返回包含 `result` 的对象；`result` 条目至少包含 `id`、`name`、`scopes`。
- 用户级与账户级目录结构相同，因此用同一个 `permission_groups` 函数处理，避免复制函数和凭据逻辑。
- 真实权限目录同时包含 `com.cloudflare.api.*` 和 `com.cloudflare.edge.*`，且 scope 可为多值；因此不能使用过时的四值 scope 枚举，也不能安全地统一补 `com.cloudflare.api.`。
- Cloudflare OpenAPI 与 cloudflare-go 将 resources leaf value 建模为任意 string，不是封闭枚举。官方示例和实测只出现 `"*"`，所以提供简单默认接口和逐项自定义接口。
- `validate` 可能先于 data source 读取求值函数，因此 unknown 必须作为正常的延迟求值信号传播。

## 验证

1. 纯单元测试覆盖权限函数的参数、完整前缀、catalog 解析、匹配顺序、重复/缺失/歧义、unknown 传播，以及 resources 默认值与自定义值。
2. `httptest` 仅覆盖公共 CIDR 的解析、HTTP 状态、响应大小、地址族校验、缓存命中、失败重试、并发 singleflight 和 provider 实例隔离；不存在权限 API 的 transport 测试。
3. 真实 OpenTofu e2e 验证纯 functions：HCL 字面 catalog（tuple）、`jsondecode(file(...))` catalog、`jsonencode`、null 参数错误、plan/apply/output 与二次 apply 无 diff。默认 e2e 不覆盖 `concat`，也不覆盖 CIDR functions/data source 的 protocol；公共 CIDR 的解析、HTTP 状态、缓存与并发用 hermetic 单元测试覆盖，真实网络读取属于显式验收，不让常规 CI 依赖外网。
4. 运行 `gofmt`、`go test ./...`、`go test -race -short ./...`、`go vet ./...`、`go build ./...`、`go mod verify`、tools module verify、`make generate` 及生成物 diff 检查。
5. 更新 README、examples、生成 docs、CONTEXT.md 与 ADR，确保它们只描述当前接口，不保留已删除的账户函数、旧 CIDR data source 或 provider 凭据。
