resource "vault_token_auth_backend_role" "deploy" {
  role_name             = "deploy-glob"
  allowed_policies_glob = ["app-*"]
  disallowed_policies   = ["root"]
}
