# Compliant: web grounding type unset.
resource "google_discovery_engine_assistant" "pass_example" {
  location      = "global"
  collection_id = "default_collection"
  engine_id     = "assistant-app"
  assistant_id  = "default_assistant"
  display_name  = "Default assistant"
}
