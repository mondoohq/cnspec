# Non-compliant: member grants access to allUsers.
resource "google_vertex_ai_reasoning_engine_iam_member" "fail_example" {
  region           = "us-central1"
  reasoning_engine = "support-agent"
  role             = "roles/aiplatform.user"
  member           = "allUsers"
}
