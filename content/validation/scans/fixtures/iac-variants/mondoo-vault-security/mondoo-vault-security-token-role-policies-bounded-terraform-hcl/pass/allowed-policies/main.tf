resource "vault_token_auth_backend_role" "ci" {
  role_name        = "ci-named"
  allowed_policies = ["app"]
  orphan           = true
}
