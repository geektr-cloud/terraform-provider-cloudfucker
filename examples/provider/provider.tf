terraform {
  required_providers {
    cloudfucker = {
      source = "geektr-cloud/cloudfucker"
    }
  }
}

# The provider has no HCL arguments.
provider "cloudfucker" {}
