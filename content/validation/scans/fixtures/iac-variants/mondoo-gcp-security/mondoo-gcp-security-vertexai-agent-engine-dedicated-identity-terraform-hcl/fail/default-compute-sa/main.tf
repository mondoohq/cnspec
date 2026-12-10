# Non-compliant: agent runs as the default Compute Engine service account.
resource "google_vertex_ai_reasoning_engine" "fail_example" {
  display_name = "support-agent"
  region       = "us-central1"

  spec {
    service_account = "123456789012-compute@developer.gserviceaccount.com"
  }
}
