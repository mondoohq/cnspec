resource "vault_auth_backend" "approle" {
  type = "approle"
  path = "approle-ttl-pass"
}

resource "vault_approle_auth_backend_role" "app" {
  backend        = vault_auth_backend.approle.path
  role_name      = "app"
  token_policies = ["default"]
  secret_id_ttl  = 3600
  token_ttl      = 3600
  token_max_ttl  = 86400
}
