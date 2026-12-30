# Edge compute features are off, but Portainer 2.45 still registers Edge
# agents, so enforce_edge_id is still required.
resource "portainer_settings" "this" {
  enable_edge_compute_features = false
}
