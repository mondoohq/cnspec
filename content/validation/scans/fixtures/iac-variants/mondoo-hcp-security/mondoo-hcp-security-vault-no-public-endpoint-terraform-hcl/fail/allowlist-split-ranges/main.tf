resource "hcp_vault_cluster" "secrets" {
  cluster_id      = "secrets"
  hvn_id          = hcp_hvn.main.hvn_id
  public_endpoint = true

  ip_allowlist {
    address     = "0.0.0.0/1"
    description = "lower half"
  }

  ip_allowlist {
    address     = "128.0.0.0/1"
    description = "upper half"
  }
}
