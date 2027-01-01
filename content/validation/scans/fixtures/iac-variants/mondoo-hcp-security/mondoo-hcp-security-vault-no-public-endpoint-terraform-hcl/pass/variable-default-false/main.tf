variable "public_endpoint" {
  type    = bool
  default = false
}

resource "hcp_vault_cluster" "secrets" {
  cluster_id      = "secrets"
  hvn_id          = hcp_hvn.main.hvn_id
  public_endpoint = var.public_endpoint
}
