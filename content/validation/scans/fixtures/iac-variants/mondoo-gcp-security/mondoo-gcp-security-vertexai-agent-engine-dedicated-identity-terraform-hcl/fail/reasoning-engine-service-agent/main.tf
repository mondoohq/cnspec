# Non-compliant: agent names the shared Reasoning Engine service agent explicitly.
resource "google_vertex_ai_reasoning_engine" "fail_example" {
  display_name = "support-agent"
  region       = "us-central1"

  spec {
    service_account = "service-123456789012@gcp-sa-aiplatform-re.iam.gserviceaccount.com"
  }
}
