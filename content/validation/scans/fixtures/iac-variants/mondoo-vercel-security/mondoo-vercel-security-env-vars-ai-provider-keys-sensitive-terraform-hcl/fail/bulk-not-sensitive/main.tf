resource "vercel_project_environment_variables" "app" {
  project_id = "prj_example"
  variables = [
    {
      key       = "MISTRAL_API_KEY"
      value     = "mistral-example"
      target    = ["production", "preview"]
      sensitive = false
    },
  ]
}
