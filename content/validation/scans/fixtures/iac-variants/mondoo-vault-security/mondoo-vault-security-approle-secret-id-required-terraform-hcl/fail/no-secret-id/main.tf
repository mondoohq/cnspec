resource "vault_auth_backend" "approle" {
  type = "approle"
  path = "approle-nosecret"
}

resource "vault_approle_auth_backend_role" "app" {
  backend           = vault_auth_backend.approle.path
  role_name         = "app"
  token_policies    = ["default"]
  bind_secret_id    = false
  token_bound_cidrs = ["10.0.0.0/8"]
}
