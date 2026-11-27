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

# The official cloudflare data source fetches the permission catalog. Its
# credentials and API request belong to the cloudflare provider; cloudfucker
# only reads the returned object.
data "cloudflare_api_token_permission_groups_list" "all" {}

# The official cloudflare provider manages the token lifecycle. cloudfucker
# resolves permission group IDs and builds the resource map.
resource "cloudflare_api_token" "zone_dns_read" {
  name = "zone-dns-read"

  policies = [{
    effect = "allow"

    # "all" above is the data source instance name; pass the whole data source
    # object, not data.cloudflare_api_token_permission_groups_list.all.result.
    # requests maps each full scope to the permission group names for it.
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
