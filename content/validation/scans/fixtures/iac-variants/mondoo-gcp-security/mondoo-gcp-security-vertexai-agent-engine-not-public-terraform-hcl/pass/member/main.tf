# Compliant: member grants query access to a named service account.
resource "google_vertex_ai_reasoning_engine_iam_member" "pass_example" {
  region           = "us-central1"
  reasoning_engine = "support-agent"
  role             = "roles/aiplatform.user"
  member           = "serviceAccount:caller@my-project.iam.gserviceaccount.com"
}
