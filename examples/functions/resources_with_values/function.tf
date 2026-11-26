variable "cloudflare_account_id" {
  type = string
}

variable "cloudflare_zone_id" {
  type = string
}

output "resources_json" {
  value = jsonencode(provider::cloudfucker::resources_with_values({
    "com.cloudflare.api.account.${var.cloudflare_account_id}"   = "*"
    "com.cloudflare.api.account.zone.${var.cloudflare_zone_id}" = "read"
  }))
}
