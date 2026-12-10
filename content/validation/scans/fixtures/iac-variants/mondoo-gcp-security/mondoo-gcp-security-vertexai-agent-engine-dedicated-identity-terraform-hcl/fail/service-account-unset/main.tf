# Non-compliant: identity type SERVICE_ACCOUNT without a service account falls back to the shared service agent.
resource "google_vertex_ai_reasoning_engine" "fail_example" {
  display_name = "support-agent"
  region       = "us-central1"

  spec {
    identity_type   = "SERVICE_ACCOUNT"
    agent_framework = "google-adk"
  }
}
