resource "vault_token_auth_backend_role" "deploy" {
  role_name             = "deploy-star"
  allowed_policies_glob = ["*"]
}
