resource "vault_token_auth_backend_role" "admin" {
  role_name        = "admin-root"
  allowed_policies = ["default", "root"]
}
