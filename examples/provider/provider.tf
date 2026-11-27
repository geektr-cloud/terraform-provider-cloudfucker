terraform {
  required_version = ">= 1.11"

  required_providers {
    cloudfucker = {
      source = "geektr-cloud/cloudfucker"
    }
  }
}

# cloudfucker has no provider configuration. Permission catalogs come from the
# official cloudflare provider's data sources; Cloudflare credentials belong
# there, not here.
provider "cloudfucker" {}
