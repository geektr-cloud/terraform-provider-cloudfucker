# terraform-provider-cloudfucker

Cloudfucker 是只面向 OpenTofu 的辅助 provider。它不创建、更新或删除 Cloudflare API Token；Token 的生命周期仍由官方 `cloudflare` provider 的 `cloudflare_api_token`、`cloudflare_account_token` 等资源管理。Cloudfucker 负责两类工作：

- 从 Cloudflare 权限目录把权限名称解析成 Token Policy 需要的 permission group ID。
- 构造 Token Policy 的 resource map，并读取 Cloudflare 公开发布的 IP 网段。

它注册了 6 个 provider function 和 2 个 data source：

| 接口 | 返回 |
| --- | --- |
| `provider::cloudfucker::permission_groups(scope, names)` | `list(object({ id = string }))` |
| `provider::cloudfucker::account_permission_groups(account_id, scope, names)` | `list(object({ id = string }))` |
| `provider::cloudfucker::resources(keys)` | `map(string)`，每个 value 为 `"*"` |
| `provider::cloudfucker::resources_with_values(values)` | `map(string)`，value 原样透传 |
| `provider::cloudfucker::ipv4_cidrs()` | `list(string)` |
| `provider::cloudfucker::ipv6_cidrs()` | `list(string)` |
| `data.cloudfucker_ipv4_cidrs` | computed `cidrs: list(string)` |
| `data.cloudfucker_ipv6_cidrs` | computed `cidrs: list(string)` |

Provider address：`registry.opentofu.org/geektr-cloud/cloudfucker`。

## 要求

- OpenTofu >= 1.11。CI 覆盖 1.11.11 与 1.13.9。
- 开发需要 Go >= 1.27.4。

本项目只声明 OpenTofu 支持，不承诺 Terraform 可用。CI 和 Release 只针对 OpenTofu；CI 中安装 Terraform 仅用于 `tfplugindocs` 生成和校验文档，不代表 provider 支持 Terraform 运行时。

## 快速开始

下面的配置把两个 scope 的权限查询结果 `concat` 到一起，把 `resources` 返回的 map `jsonencode` 后交给官方 Token 资源：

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

variable "cloudflare_account_id" {
  type = string
}

variable "cloudflare_zone_id" {
  type = string
}

# 凭据通常通过环境变量提供，见下文“凭据”一节。
provider "cloudfucker" {}
provider "cloudflare" {}

locals {
  # permission_groups 返回 list(object({ id = string }))，
  # 例如 [{ id = "..." }, ...]。
  zone_groups = provider::cloudfucker::permission_groups(
    "com.cloudflare.api.account.zone",
    ["DNS Read", "Zone Settings Read"],
  )

  edge_worker_groups = provider::cloudfucker::permission_groups(
    "com.cloudflare.edge.workers.script",
    ["Workers Scripts Read"],
  )

  # 不同 scope 的结果可以直接 concat。
  permission_groups = concat(local.zone_groups, local.edge_worker_groups)

  # resources 返回 map(string)，value 全是 "*"；jsonencode 后交给
  # policy 的 resources 字段。
  resources = provider::cloudfucker::resources([
    "com.cloudflare.api.account.${var.cloudflare_account_id}",
    "com.cloudflare.api.account.zone.${var.cloudflare_zone_id}",
  ])
}

# 用户级 API Token，由官方 cloudflare provider 管理。
resource "cloudflare_api_token" "example" {
  name = "cloudfucker-user-token"

  policies = [{
    effect            = "allow"
    permission_groups = local.permission_groups
    resources         = jsonencode(local.resources)
  }]
}

# 账户级 API Token；当前官方资源名是 cloudflare_account_token。
resource "cloudflare_account_token" "example" {
  account_id = var.cloudflare_account_id
  name       = "cloudfucker-account-token"

  policies = [{
    effect = "allow"
    permission_groups = provider::cloudfucker::account_permission_groups(
      var.cloudflare_account_id,
      "com.cloudflare.api.account",
      ["Account Settings Read", "Workers Scripts Read"],
    )
    resources = jsonencode(provider::cloudfucker::resources([
      "com.cloudflare.api.account.${var.cloudflare_account_id}",
    ]))
  }]
}
```

`permission_groups` 和 `account_permission_groups` 的返回值可以直接放进 `cloudflare_api_token` 或 `cloudflare_account_token` 的 `policies[*].permission_groups`。Cloudfucker 只读取公开的权限元数据，不会修改 Cloudflare 上的 Token。

## scope 和 resource key 必须写完整

`scope` 与 `resources` / `resources_with_values` 的 key 只接受完整标识：

- `com.cloudflare.api.*`
- `com.cloudflare.edge.*`

不支持 `account.zone`、`api.account.zone`、`zone` 之类的简写，也不会自动补 `com.cloudflare.api.` 前缀。原因是真实权限目录同时包含 `com.cloudflare.api.*` 和 `com.cloudflare.edge.*`（例如 R2、Workers 相关权限），而且同一个 permission group 可以有多个 scope。自动补前缀或猜测简写可能悄悄选错条目，所以本项目选择直接报错。

补充约束：

- `names` 按 Cloudflare 返回的 `name` 做大小写敏感的精确匹配。
- 缺失名称、同一 scope 下同名条目有多个、重复输入名称、空名称都会报错，不静默跳过。
- 空 `names` 返回空列表，并且不会发起权限目录请求；但参数类型、null/unknown 和 `scope` 仍会先校验。
- `permission_groups` 读用户级目录 `user/tokens/permission_groups`；`account_permission_groups` 读账户级目录 `accounts/{account_id}/tokens/permission_groups`。受限 Token 可能能读账户目录但读不到用户目录，二者需要分别验证。
- `account_permission_groups` 的 `account_id` 必须是非空字符串。

## resources 与 resources_with_values

`resources(keys)` 把每个 key 映射到 `"*"`，返回 `map(string)`。`resources_with_values(values)` 在完成 key 校验后原样返回传入的 map。

- `resources` 的 `keys` 不能为空 key、重复 key 或非法 key；空列表返回空 map。
- `resources_with_values` 的 value 可以是任意非空字符串，不枚举、不限制为读/写值；空字符串和 null 会报错，空 map 有效。
- value 不是权限档位。读、写、编辑等授权级别由 `effect` 和 `permission_groups` 表达；`resources` 的 value 只是资源选择值，Cloudfucker 不对它做业务解释。
- key 必须是完整前缀加非空后缀；不允许空白或控制字符，也不允许空的点分段。除这些约束外不限制字符集合（包括 `: @ % + ,` 和非 ASCII 字符），由 `jsonencode(...)` 负责安全转义。
- Cloudflare 还支持嵌套的 `map[string]map[string]string` resources，但公开资料没有说明其通用业务语义。本期不抽象嵌套结构；需要时直接对原生结构使用 `jsonencode`。

返回的 map 交给官方 Token 资源时，必须 `jsonencode(...)`，例如：

```hcl
resources = jsonencode(local.resources)
```

## 凭据

Provider 复刻 Cloudflare 官方 provider v5.29.0 的六个配置字段。每个字段都可以在 HCL 中配置，也可以用对应环境变量提供：

| HCL 字段 | 环境变量 | 说明 |
| --- | --- | --- |
| `api_token` | `CLOUDFLARE_API_TOKEN` | Sensitive；走 `Authorization: Bearer`，官方格式校验 |
| `api_key` | `CLOUDFLARE_API_KEY` | Sensitive；走 `X-Auth-Key`，必须同时提供 `email` |
| `email` | `CLOUDFLARE_EMAIL` | 与 `api_key` 配套，走 `X-Auth-Email` |
| `api_user_service_key` | `CLOUDFLARE_API_USER_SERVICE_KEY` | Sensitive；走 `X-Auth-User-Service-Key` |
| `base_url` | `CLOUDFLARE_BASE_URL` | 覆盖 API endpoint，默认 `https://api.cloudflare.com/client/v4/` |
| `user_agent_operator_suffix` | `CLOUDFLARE_USER_AGENT_OPERATOR_SUFFIX` | 替换 User-Agent 中的 OpenTofu 版本后缀 |

逐字段优先级固定为：

1. HCL 中的非 null 值优先；显式空字符串也算已配置，会覆盖环境变量。
2. HCL 未配置时，读取该字段对应的环境变量。
3. 两者都没有时，该字段未设置。

每个字段独立解析，不会因为某一个字段来自 HCL 就整体忽略环境变量。

认证冲突行为完全照官方 provider：不额外增加多种认证方式的互斥校验。同时配置多个凭据时，对应的认证 header 会同时发送，由 Cloudflare 决定结果；请只配置一种认证方式。敏感值不会进入日志或 diagnostics。

## validate 阶段的凭据

OpenTofu 在执行 `tofu validate` 时可能先对 provider functions 求值，之后才执行 provider 的 `Configure`。权限函数在这个阶段只能从环境变量懒初始化凭据：

- 如果只把 `api_token` / `api_key` / `email` / `api_user_service_key` 写在 provider HCL 中，`validate` 可能先报“凭据未配置”。HCL-only 不保证该场景可用。
- 需要让权限函数在 `validate` 阶段也工作时，必须设置对应环境变量。
- 推荐始终通过环境变量提供 Cloudflare 凭据，尤其是希望 `tofu validate` 在不依赖 provider `Configure` 的情况下通过时。

公共 CIDR 的 functions 和 data sources 不需要任何凭据，因此不受这一限制影响。

## Cloudflare 公共 IP 网段

```hcl
provider::cloudfucker::ipv4_cidrs()
provider::cloudfucker::ipv6_cidrs()
```

```hcl
data "cloudfucker_ipv4_cidrs" "current" {}
data "cloudfucker_ipv6_cidrs" "current" {}
```

分别读取 `https://www.cloudflare.com/ips-v4` 和 `https://www.cloudflare.com/ips-v6`。这些请求：

- 不发送 Cloudflare 凭据，也不需要登录。
- 不受 provider `base_url` 设置影响。
- 保留服务端顺序和原始 CIDR 文本。
- 忽略空行；空结果、非法 CIDR 或错误的地址族都会报错。

## 缓存、并发与状态

缓存和 singleflight group 都属于 provider 实例，不使用包级可变状态：

- 权限目录按 API base URL、凭据身份摘要、用户/账户目录类型和 account ID 分 key。Token 本身不会出现在 key、日志或错误中。
- CIDR 按地址族分 key，与凭据无关。
- 同一 key 的并发 miss 用 `singleflight` 合并；共享请求不受单个调用方取消影响，每个调用方仍独立响应自身的取消。不同 key 可以并行。
- 只缓存完整且校验成功的响应；错误、部分结果和取消不缓存。
- 缓存没有 TTL，持续到 provider 进程退出。不承诺跨 CLI 进程去重；不同进程可能各自请求一次。也没有写后失效机制，Cloudflare 侧的权限变化不会在同一进程内自动反映。
- 返回给调用方的 slice/map 是副本，避免共享数据被修改。

data source 的结果会进入 state，function 的返回值也可能进入 plan/state。它们只包含公开的权限元数据、资源 key 和公共 CIDR，不包含凭据。

## 本地开发与测试

```bash
go test ./...                 # 单元测试；有 tofu 时运行真实 OpenTofu e2e
go test -race -short ./...    # -short 跳过需要 tofu 的 e2e
go vet ./...
go build ./...
go mod verify
(cd tools && go mod verify)
```

单元测试使用 `httptest` 和可替换的 endpoint，覆盖权限目录、公共 CIDR 解析，以及 CIDR data source 的 schema/state/错误路径；这些测试不访问真实网络，也不依赖真实凭据。

e2e 在本机构建 provider，通过临时 `dev.tfrc` 的 `dev_overrides`，用真实 `tofu validate/plan/apply/output` 加本地 fake Cloudflare API 验证 permission group functions、`concat`、`jsonencode`、resource map functions、plan/apply/output 和二次 apply 无 diff。没有 `tofu` 或使用 `-short` 时自动 skip。公共 CIDR 的真实网络访问属于显式验收，不在常规单元测试或默认 e2e 中执行。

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

本 provider 尚未发布到 OpenTofu Registry，目前也没有 GitHub Release；在发布之前请使用上面的 `dev_overrides` 方式本地运行。
