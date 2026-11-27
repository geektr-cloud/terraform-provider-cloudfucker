# Cloudfucker

Cloudfucker 为 OpenTofu 配置提供 Cloudflare API Token 授权构造与 Cloudflare 公共网段查询能力。它没有 provider 配置或凭据；权限目录由官方 `cloudflare` provider 的 data source 获取。

## Language

**Permission Group Catalog**:
Cloudflare 提供的权限目录，分为用户级目录和由 account ID 定位的账户级目录；同一权限条目可以具有多个 scope。Cloudfucker 把整个官方 data source 对象当作 catalog 输入，只读取其中的 `result`。
_Avoid_: permission list、role catalog、raw API response

**Permission Group**:
Permission Group Catalog 中的授权单元，以 ID 引用，并通过名称与 scope 识别。
_Avoid_: permission、role

**Account Token**:
Cloudflare 账户持有的 API Token；官方 v5 对应资源名为 cloudflare_account_token。
_Avoid_: account_api_token、user token

**Token Policy**:
一条 API Token 授权规则，由允许或拒绝效果、一组 Permission Group 和适用资源共同构成。
_Avoid_: permission set、access rule

**Resource Map**:
Token Policy 的适用资源集合，以 Cloudflare 资源选择键映射到资源选择值；值可以是 `"*"` 或其他任意非空字符串，编码为 JSON 后供官方 token 资源使用。
_Avoid_: resource string、resource JSON

**Cloudflare IP Ranges**:
Cloudflare 公开发布的 IPv4 或 IPv6 CIDR 网段集合，查询不需要凭据。
_Avoid_: provider networks、account IPs
