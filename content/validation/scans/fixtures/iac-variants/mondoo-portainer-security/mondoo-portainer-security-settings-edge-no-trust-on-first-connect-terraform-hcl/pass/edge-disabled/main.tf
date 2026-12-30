# Edge compute features are off and trust_on_first_connect is unset, so
# new Edge agents still wait for an administrator.
resource "portainer_settings" "this" {
  enable_edge_compute_features = false
}
