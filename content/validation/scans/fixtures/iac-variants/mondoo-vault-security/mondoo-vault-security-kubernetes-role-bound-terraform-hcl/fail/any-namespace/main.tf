resource "vault_auth_backend" "kubernetes" {
  type = "kubernetes"
  path = "k8s-anyns"
}

resource "vault_kubernetes_auth_backend_role" "app" {
  backend                          = vault_auth_backend.kubernetes.path
  role_name                        = "app"
  bound_service_account_names      = ["app"]
  bound_service_account_namespaces = ["*"]
  token_policies                   = ["default"]
}
