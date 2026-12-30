# Non-compliant: binding includes allAuthenticatedUsers.
resource "google_vertex_ai_reasoning_engine_iam_binding" "fail_example" {
  region           = "us-central1"
  reasoning_engine = "support-agent"
  role             = "roles/aiplatform.user"

  members = [
    "group:agent-callers@example.com",
    "allAuthenticatedUsers",
  ]
}
