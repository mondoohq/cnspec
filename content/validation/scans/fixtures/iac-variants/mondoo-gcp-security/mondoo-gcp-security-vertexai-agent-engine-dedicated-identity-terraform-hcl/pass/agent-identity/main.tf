# Compliant: agent runs with its own agent identity.
resource "google_vertex_ai_reasoning_engine" "pass_example" {
  display_name = "support-agent"
  region       = "us-central1"

  spec {
    identity_type = "AGENT_IDENTITY"
  }
}
