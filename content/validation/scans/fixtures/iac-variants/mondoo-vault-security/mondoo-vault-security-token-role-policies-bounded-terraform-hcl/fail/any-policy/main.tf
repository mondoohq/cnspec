resource "vault_token_auth_backend_role" "ops" {
  role_name           = "ops-any"
  disallowed_policies = ["root"]
}
