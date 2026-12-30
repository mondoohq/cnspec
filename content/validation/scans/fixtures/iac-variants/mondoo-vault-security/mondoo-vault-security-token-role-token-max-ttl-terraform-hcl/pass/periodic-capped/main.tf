resource "vault_token_auth_backend_role" "agent" {
  role_name              = "agent-capped"
  allowed_policies       = ["app"]
  token_period           = 3600
  token_explicit_max_ttl = 86400
}
