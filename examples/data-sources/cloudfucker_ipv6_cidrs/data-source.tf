data "cloudfucker_ipv6_cidrs" "current" {}

output "cloudflare_ipv6_cidrs" {
  value = data.cloudfucker_ipv6_cidrs.current.cidrs
}
