resource "vault_token_auth_backend_role" "ci" {
  role_name              = "ci-capped"
  allowed_policies       = ["app"]
  token_explicit_max_ttl = 3600
}
