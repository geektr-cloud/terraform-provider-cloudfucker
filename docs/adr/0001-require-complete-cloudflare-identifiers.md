# Require complete Cloudflare identifiers

Cloudflare permission scopes include both `com.cloudflare.api.*` and `com.cloudflare.edge.*`, and one permission group can have multiple scopes. Cloudfucker therefore accepts only complete identifiers for permission scopes and resource keys instead of treating every short value as `com.cloudflare.api.*`; this avoids ambiguous or silently wrong rewrites while remaining open to additional Cloudflare resource types.
