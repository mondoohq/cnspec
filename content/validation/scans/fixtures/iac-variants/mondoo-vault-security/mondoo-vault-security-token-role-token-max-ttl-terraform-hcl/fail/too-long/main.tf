resource "vault_token_auth_backend_role" "ci" {
  role_name              = "ci-week"
  allowed_policies       = ["app"]
  token_explicit_max_ttl = 604800
}
