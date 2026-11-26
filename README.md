# terraform-provider-cloudfucker

一个只提供一个 provider function 的 OpenTofu provider：

- `provider::cloudfucker::add(a, b)`：接收两个 number，返回它们的和，例如 `add(1, 2)` 返回 `3`。

Provider 没有 HCL 配置、环境变量、网络请求、resource、data source 或 ephemeral resource。数值用 `big.Float` 做任意精度相加，不经过 `float64`。

Provider address：`registry.opentofu.org/geektr-cloud/cloudfucker`。

## 要求

- OpenTofu >= 1.11（CI 覆盖 1.11.11 与 1.13.9）
- Go >= 1.27.4

## HCL 用法

```hcl
terraform {
  required_providers {
    cloudfucker = {
      source = "geektr-cloud/cloudfucker"
    }
  }
}

provider "cloudfucker" {}

output "sum" {
  value = provider::cloudfucker::add(2, 3)
}
```

## 本地开发与测试

```bash
go test ./...                 # 单元测试 + 真实 OpenTofu e2e
go test -race -short ./...    # -short 会跳过需要 tofu 的 e2e
go vet ./...
go build ./...
```

e2e 在本机构建 provider，通过临时 `dev.tfrc` 的 `dev_overrides` 使用真实 `tofu validate/plan/apply/output` 验证 `add(2, 3) = 5`。没有 `tofu` 或使用 `-short` 时自动 skip，不访问网络。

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

文档由 provider schema 与 `examples/` 实际生成，不要手写：

```bash
make generate
```

`make generate` 会格式化 `examples/`，再通过独立 `tools` module 中固定的 `tfplugindocs v0.25.0` 生成 `docs/index.md` 与 `docs/functions/add.md`。

## Release 与 Registry 状态

Release 由 `v*` tag 触发 GitHub Actions：GoReleaser 为 linux/darwin/windows 的 amd64/arm64 构建 zip，生成 `SHA256SUMS`，用隔离私钥对 checksum 做 detached GPG 签名，并附带 `terraform-registry-manifest.json`（protocol 6.0）。签名密钥通过 `OPENTOFU_GPG_*` secrets 注入。

本 provider 尚未发布到 OpenTofu Registry，目前也没有 GitHub Release；在发布之前请使用上面的 `dev_overrides` 方式本地运行。
