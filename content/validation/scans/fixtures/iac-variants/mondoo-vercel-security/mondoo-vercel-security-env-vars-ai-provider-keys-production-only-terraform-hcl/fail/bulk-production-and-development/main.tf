resource "vercel_project_environment_variables" "app" {
  project_id = "prj_example"
  variables = [
    {
      key       = "XAI_API_KEY"
      value     = "xai-example"
      target    = ["production", "development"]
      sensitive = true
    },
  ]
}
