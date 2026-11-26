terraform {
  required_version = ">= 1.11"

  required_providers {
    cloudfucker = {
      source = "geektr-cloud/cloudfucker"
    }
  }
}

# All arguments are optional. Credentials are normally supplied through
# environment variables; a value set here takes precedence over its
# environment variable. Use the official cloudflare provider to manage the
# token resources themselves.
provider "cloudfucker" {
  # api_token = var.cloudflare_api_token
  # api_key   = var.cloudflare_api_key
  # email     = var.cloudflare_email
  # api_user_service_key       = var.cloudflare_api_user_service_key
  # base_url                   = "https://api.cloudflare.com/client/v4/"
  # user_agent_operator_suffix = "example-operator"
}
