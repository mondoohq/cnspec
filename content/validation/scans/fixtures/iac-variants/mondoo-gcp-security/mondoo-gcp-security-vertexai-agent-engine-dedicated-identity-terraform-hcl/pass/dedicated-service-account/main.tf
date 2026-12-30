# Compliant: agent runs as a dedicated service account.
resource "google_vertex_ai_reasoning_engine" "pass_example" {
  display_name = "support-agent"
  region       = "us-central1"

  spec {
    service_account = "support-agent@my-project.iam.gserviceaccount.com"
  }
}
