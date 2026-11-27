data "cloudfucker_cidrs" "current" {}

output "cloudflare_ipv4_cidrs" {
  value = data.cloudfucker_cidrs.current.ipv4
}

output "cloudflare_ipv6_cidrs" {
  value = data.cloudfucker_cidrs.current.ipv6
}
