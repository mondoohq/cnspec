# Compliant: binding lists named principals only.
resource "google_vertex_ai_reasoning_engine_iam_binding" "pass_example" {
  region           = "us-central1"
  reasoning_engine = "support-agent"
  role             = "roles/aiplatform.user"

  members = [
    "group:agent-callers@example.com",
    "serviceAccount:caller@my-project.iam.gserviceaccount.com",
  ]
}
