resource "vault_token_auth_backend_role" "agent" {
  role_name        = "agent-periodic"
  allowed_policies = ["app"]
  token_period     = 86400
}
