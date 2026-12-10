# Non-compliant: no spec, so the agent runs as the shared Reasoning Engine service agent.
resource "google_vertex_ai_reasoning_engine" "fail_example" {
  display_name = "support-agent"
  region       = "us-central1"
}
