resource "vault_auth_backend" "kubernetes" {
  type = "kubernetes"
  path = "k8s-ttl-periodic"
}

resource "vault_kubernetes_auth_backend_role" "app" {
  backend                          = vault_auth_backend.kubernetes.path
  role_name                        = "app"
  bound_service_account_names      = ["app"]
  bound_service_account_namespaces = ["app"]
  token_policies                   = ["default"]
  token_period                     = 3600
  token_max_ttl                    = 86400
}
