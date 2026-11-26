data "cloudfucker_ipv4_cidrs" "current" {}

output "cloudflare_ipv4_cidrs" {
  value = data.cloudfucker_ipv4_cidrs.current.cidrs
}
