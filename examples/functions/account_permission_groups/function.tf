variable "cloudflare_account_id" {
  type = string
}

output "account_permission_group_ids" {
  value = [
    for group in provider::cloudfucker::account_permission_groups(
      var.cloudflare_account_id,
      "com.cloudflare.api.account",
      ["Account Settings Read", "Workers Scripts Read"],
    ) : group.id
  ]
}
