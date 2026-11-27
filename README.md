# terraform-provider-cloudfucker

Cloudfucker 是只面向 OpenTofu 的辅助 provider。它不创建、更新或删除 Cloudflare API Token；Token 的生命周期仍由官方 `cloudflare` provider 的 `cloudflare_api_token`、`cloudflare_account_token` 等资源管理。

Cloudfucker 没有 provider 配置项、凭据、base URL、User-Agent 覆盖，也没有 Cloudflare API client。它自身不访问 Cloudflare API。权限目录由官方 `cloudflare` provider 的 data source 获取，Cloudfucker 只对传入的目录对象做纯函数解析；公共 IP 网段则从 Cloudflare 公开发布的两个固定 URL 读取。

它注册了 5 个 provider function 和 1 个 data source：

| 接口 | 返回 |
| --- | --- |
| `provider::cloudfucker::permission_groups(catalog, requests)` | `list(object({ id = string }))` |
| `provider::cloudfucker::resources(keys)` | `map(string)`，每个 value 为 `"*"` |
| `provider::cloudfucker::resources_with_values(values)` | `map(string)`，value 原样透传 |
| `provider::cloudfucker::ipv4_cidrs()` | `list(string)` |
| `provider::cloudfucker::ipv6_cidrs()` | `list(string)` |
| `data.cloudfucker_cidrs` | computed `ipv4: list(string)`、`ipv6: list(string)` |

Provider address：`registry.opentofu.org/geektr-cloud/cloudfucker`。

## 要求

- OpenTofu >= 1.11。CI 覆盖 1.11.11 与 1.13.9。
- 开发需要 Go >= 1.27.4。

本项目只声明 OpenTofu 支持，不承诺 Terraform 可用。CI 和 Release 只针对 OpenTofu；CI 中安装 Terraform 仅用于 `tfplugindocs` 生成和校验文档，不代表 provider 支持 Terraform 运行时。

## 快速开始

权限目录由官方 `cloudflare_api_token_permission_groups_list` data source 获取。Cloudflare 凭据和 API 请求都归官方 `cloudflare` provider；Cloudfucker 只读取该 data source 对象的 `result`。

下面的配置把整个 data source 对象传给 `permission_groups`，请求 `com.cloudflare.api.account.zone` scope 下的 `DNS Read`，再把返回的 permission group ID 直接赋给官方 Token 资源的 `policies[*].permission_groups`：

```hcl
terraform {
  required_version = ">= 1.11"

  required_providers {
    cloudfucker = {
      source = "geektr-cloud/cloudfucker"
    }
    cloudflare = {
      source = "cloudflare/cloudflare"
    }
  }
}

variable "cloudflare_zone_id" {
  type = string
}

# 官方 data source 负责凭据和 Cloudflare API 请求。
data "cloudflare_api_token_permission_groups_list" "all" {}

resource "cloudflare_api_token" "zone_dns_read" {
  name = "zone-dns-read"

  policies = [{
    effect = "allow"

    # "all" 是上面 data source 的实例名，可以换成任何合法名称。
    # 传整个对象；不要传 .result。
    permission_groups = provider::cloudfucker::permission_groups(
      data.cloudflare_api_token_permission_groups_list.all,
      {
        "com.cloudflare.api.account.zone" = ["DNS Read"]
      },
    )

    resources = jsonencode(provider::cloudfucker::resources([
      "com.cloudflare.api.account.zone.${var.cloudflare_zone_id}",
    ]))
  }]
}
```

`permission_groups` 返回的列表可以直接放进 `policies[*].permission_groups`；`resources` 返回的 map 经 `jsonencode(...)` 后放进同一 policy 的 `resources` 字段。Cloudfucker 不会修改 Cloudflare 上的 Token。

### 账户级 Token

账户级权限目录使用官方 `cloudflare_account_api_token_permission_groups_list` data source。它的对象结构与用户级目录相同，因此仍传给同一个 `permission_groups` 函数，不需要单独的账户函数：

```hcl
data "cloudflare_account_api_token_permission_groups_list" "all" {
  account_id = var.cloudflare_account_id
}

resource "cloudflare_account_token" "account_settings_read" {
  account_id = var.cloudflare_account_id
  name       = "account-settings-read"

  policies = [{
    effect = "allow"
    permission_groups = provider::cloudfucker::permission_groups(
      data.cloudflare_account_api_token_permission_groups_list.all,
      {
        "com.cloudflare.api.account" = ["Account Settings Read"]
      },
    )
    resources = jsonencode(provider::cloudfucker::resources([
      "com.cloudflare.api.account.${var.cloudflare_account_id}",
    ]))
  }]
}
```

## permission_groups 的输入和结果

```hcl
provider::cloudfucker::permission_groups(catalog, requests)
```

- `catalog` 是整个权限目录 data source 对象，例如 `data.cloudflare_api_token_permission_groups_list.all`，或结构相同的 `data.cloudflare_account_api_token_permission_groups_list.all`。函数读取它的 `result` 集合；`result` 和每个条目的 `scopes` 可以是 list、set 或 tuple，因此 HCL 列表字面量和 `jsondecode(...)` 结果都能直接传入。data source 对象上的其他属性和条目上的其他字段会被忽略。
- `requests` 是 `map(list(string))`：key 是完整的 scope，value 是该 scope 下请求的权限名称列表，例如 `{ "com.cloudflare.api.account.zone" = ["DNS Read"] }`。
- 返回 `list(object({ id = string }))`。scope 按排序后的顺序处理，同一 scope 内名称保持请求顺序；结果可直接赋给 Token policy。
- 名称按 Cloudflare 返回的 `name` 做大小写敏感的精确匹配。缺失名称、同一 scope 下同名条目有多个、同一 scope 内重复输入名称、空名称、null 值、非法 scope key 都会报错，不静默跳过。
- 空 `requests` map 返回空列表；某个 scope 的空名称列表只为该 scope 产生 0 项，不影响其他 scope。

`permission_groups` 是纯函数：不读取凭据，不发起网络请求。当 `catalog`、它的 `result`、条目中实际消费的 `id` / `name` / `scopes`，或 `requests` 中仍有 unknown 值时，函数返回 unknown list，而不是报错或编造 ID。被忽略的字段（例如条目上的 `category`、`is_selectable`，或 data source 对象上的其他顶层字段）即使 unknown 也不影响结果。真实 OpenTofu 在 `validate` 阶段可能尚未读取官方 data source，此时结果保持 unknown；依赖就绪后 OpenTofu 会重新求值。因此不需要、也不存在 Cloudfucker 侧的凭据配置，`validate` 不会因为 Cloudfucker 缺少凭据而失败。

`catalog` 或 `requests` 为 null 时，OpenTofu 会以普通的 invalid function argument 拒绝调用，不会进入函数体，也不会产生 null 结果。

## scope 和 resource key 必须写完整

`requests` 的 scope key 与 `resources` / `resources_with_values` 的 key 只接受完整标识：

- `com.cloudflare.api.*`
- `com.cloudflare.edge.*`

不支持 `account.zone`、`api.account.zone`、`zone` 之类的简写，也不会自动补 `com.cloudflare.api.` 前缀。原因是真实权限目录同时包含 `com.cloudflare.api.*` 和 `com.cloudflare.edge.*`（例如 R2、Workers 相关权限），而且同一个 permission group 可以有多个 scope。自动补前缀或猜测简写可能悄悄选错条目，所以本项目选择直接报错。完整标识的取舍记录在 [`docs/adr/0001-require-complete-cloudflare-identifiers.md`](docs/adr/0001-require-complete-cloudflare-identifiers.md)。

补充约束：

- `requests` 的每个 value 必须是非 null 的字符串列表；同一 scope 内不能有重复名称。
- 名称不在该 scope 的候选条目中、或同一 scope 下同名条目有多个，都会报错。

## resources 与 resources_with_values

`resources(keys)` 把每个 key 映射到 `"*"`，返回 `map(string)`。`resources_with_values(values)` 在完成 key 校验后原样返回传入的 map。

- `resources` 的 `keys` 不能为空 key、重复 key 或非法 key；空列表返回空 map。
- `resources_with_values` 的 value 可以是任意非空字符串，不枚举、不限制为读/写值；空字符串和 null 会报错，空 map 有效。
- value 不是权限档位。读、写、编辑等授权级别由 `effect` 和 `permission_groups` 表达；`resources` 的 value 只是资源选择值，Cloudfucker 不对它做业务解释。
- key 必须是完整前缀加非空后缀；不允许空白或控制字符，也不允许空的点分段。除这些约束外不限制字符集合（包括 `: @ % + ,` 和非 ASCII 字符），由 `jsonencode(...)` 负责安全转义。
- `resources` 的 `keys` 或 `resources_with_values` 的 `values` 参数为 null 时，OpenTofu 以普通的 invalid function argument 拒绝调用，不进入函数体。
- Cloudflare 还支持嵌套的 `map[string]map[string]string` resources，但公开资料没有说明其通用业务语义。本期不抽象嵌套结构；需要时直接对原生结构使用 `jsonencode`。

返回的 map 交给官方 Token 资源时，必须 `jsonencode(...)`，例如：

```hcl
resources = jsonencode(local.resources)
```

## Cloudflare 公共 IP 网段

```hcl
provider::cloudfucker::ipv4_cidrs()
provider::cloudfucker::ipv6_cidrs()
```

```hcl
data "cloudfucker_cidrs" "current" {}
```

`cloudfucker_cidrs` 一次读取两个地址族，computed 属性为 `ipv4` 与 `ipv6`，都是 `list(string)`。只有两个地址族都读取成功才会写入 state，避免留下部分结果。

这些请求分别读取 `https://www.cloudflare.com/ips-v4` 和 `https://www.cloudflare.com/ips-v6`，并且：

- 不发送 Cloudflare 凭据，也不需要登录。
- 不受任何 provider 配置影响，因为 Cloudfucker 没有 base URL 或其他配置项。
- 保留服务端顺序和原始 CIDR 文本。
- 忽略空行；空结果、非法 CIDR 或错误的地址族都会报错。

## 缓存、并发与状态

Cloudfucker 只缓存公开 CIDR；权限函数是纯函数，没有权限目录缓存，也没有权限 API client。

缓存和 singleflight group 都属于 provider 实例，不使用包级可变状态：

- CIDR 按地址族分 key，与凭据无关。
- 同一 key 的并发 miss 用 `singleflight` 合并；共享请求不受单个调用方取消影响，每个调用方仍独立响应自身的取消。不同地址族可以并行。
- 只缓存完整且校验成功的响应；错误、部分结果和取消不缓存。
- 缓存没有 TTL，持续到 provider 进程退出。不承诺跨 CLI 进程去重；不同进程可能各自请求一次。
- 返回给调用方的 slice 是副本，避免共享数据被修改。

`cloudfucker_cidrs` 的结果和 CIDR functions 的返回值可能进入 state 或 plan。它们只包含公开 CIDR，不包含凭据或 Cloudflare 账户数据。

## 本地开发与测试

```bash
go test ./...                 # 单元测试；有 tofu 时运行真实 OpenTofu e2e
go test -race -short ./...    # -short 跳过需要 tofu 的 e2e
go vet ./...
go build ./...
go mod verify
(cd tools && go mod verify)
```

单元测试覆盖纯权限函数的参数、catalog 解析、名称匹配与错误路径，resource map 的 key 校验，公共 CIDR 解析，以及 `cloudfucker_cidrs` data source 的 schema/state/错误处理。这些测试不访问真实网络，也不依赖真实 Cloudflare 凭据。

e2e 在本机构建 provider，通过临时 `dev.tfrc` 的 `dev_overrides`，用真实 `tofu validate/plan/apply/output` 验证纯 functions：HCL 字面 catalog（tuple）、`jsondecode(file(...))` catalog、`permission_groups`、`jsonencode`、resource map functions 和 null 参数错误，以及 plan/apply/output 与二次 apply 无 diff。没有 `tofu` 或使用 `-short` 时自动 skip。默认 e2e 不覆盖 `concat`，也不覆盖 CIDR functions/data source 的 protocol。公共 CIDR 的解析、HTTP 状态、缓存与并发由 hermetic 单元测试覆盖；真实网络读取属于显式验收，不在常规单元测试或默认 e2e 中执行。

手工试用：

```bash
go build -o /tmp/cloudfucker/terraform-provider-cloudfucker .
cat >/tmp/cloudfucker/dev.tfrc <<'EOF'
provider_installation {
  dev_overrides {
    "registry.opentofu.org/geektr-cloud/cloudfucker" = "/tmp/cloudfucker"
  }
  direct {}
}
EOF
TF_CLI_CONFIG_FILE=/tmp/cloudfucker/dev.tfrc tofu plan
```

## 生成文档

`docs/index.md`、`docs/functions/` 和 `docs/data-sources/` 由 provider schema 与 `examples/` 生成，不要手改：

```bash
make generate
```

`make generate` 会先对 `examples/` 运行 `tofu fmt -recursive`，再用独立 `tools` module 中固定的 `tfplugindocs v0.25.0` 生成文档并执行 validate。CI 在 OpenTofu 1.13.9 任务中检查生成物没有 diff。`docs/adr/` 是人工维护的设计记录，不属于生成物。

## Release 与 Registry 状态

Release 由 `v*` tag 触发 GitHub Actions：GoReleaser 为 linux/darwin/windows 的 amd64/arm64 构建 zip，生成 `SHA256SUMS`，用隔离私钥对 checksum 做 detached GPG 签名，并附带 `terraform-registry-manifest.json`（protocol 6.0）。签名密钥通过 `OPENTOFU_GPG_*` secrets 注入。

首个版本已发布为 [GitHub Release v0.1.0](https://github.com/geektr-cloud/terraform-provider-cloudfucker/releases/tag/v0.1.0)，但尚未提交 OpenTofu Registry 收录。上面的 `dev_overrides` 方式仍可用于本地运行未发布改动。
