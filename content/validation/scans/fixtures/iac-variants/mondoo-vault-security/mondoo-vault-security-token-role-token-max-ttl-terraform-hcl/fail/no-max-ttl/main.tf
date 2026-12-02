resource "vault_token_auth_backend_role" "ci" {
  role_name        = "ci-unbounded"
  allowed_policies = ["app"]
}
