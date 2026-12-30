# Non-compliant: web grounding type WEB_GROUNDING_TYPE_GOOGLE_SEARCH.
resource "google_discovery_engine_assistant" "fail_example" {
  location      = "global"
  collection_id = "default_collection"
  engine_id     = "assistant-app"
  assistant_id  = "default_assistant"
  display_name  = "Default assistant"

  web_grounding_type = "WEB_GROUNDING_TYPE_GOOGLE_SEARCH"
}
