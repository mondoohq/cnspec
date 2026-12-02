resource "vault_jwt_auth_backend" "jwt" {
  path               = "jwt-pass"
  oidc_discovery_url = "https://token.actions.githubusercontent.com"
  bound_issuer       = "https://token.actions.githubusercontent.com"
}

resource "vault_jwt_auth_backend_role" "deploy" {
  backend         = vault_jwt_auth_backend.jwt.path
  role_name       = "deploy"
  role_type       = "jwt"
  user_claim      = "sub"
  bound_audiences = ["https://github.com/example"]
  bound_claims = {
    repository = "example/app"
  }
  token_policies = ["default"]
}
