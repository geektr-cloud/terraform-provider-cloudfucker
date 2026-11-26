output "permission_group_ids" {
  value = [
    for group in provider::cloudfucker::permission_groups(
      "com.cloudflare.api.account.zone",
      ["DNS Read", "Zone Settings Read"],
    ) : group.id
  ]
}
