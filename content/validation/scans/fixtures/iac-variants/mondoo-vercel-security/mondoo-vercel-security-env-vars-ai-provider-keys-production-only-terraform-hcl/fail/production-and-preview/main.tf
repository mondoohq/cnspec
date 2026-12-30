resource "vercel_project_environment_variable" "gateway" {
  project_id = "prj_example"
  key        = "AI_GATEWAY_API_KEY"
  value      = "gateway-key"
  target     = ["production", "preview"]
  sensitive  = true
}
