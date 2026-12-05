resource "vercel_project_environment_variables" "app" {
  project_id = "prj_example"
  variables = [
    {
      key       = "AI_GATEWAY_API_KEY"
      value     = "gateway-production"
      target    = ["production"]
      sensitive = true
    },
    {
      key       = "AI_GATEWAY_API_KEY"
      value     = "gateway-preview"
      target    = ["preview", "development"]
      sensitive = true
    },
  ]
}
