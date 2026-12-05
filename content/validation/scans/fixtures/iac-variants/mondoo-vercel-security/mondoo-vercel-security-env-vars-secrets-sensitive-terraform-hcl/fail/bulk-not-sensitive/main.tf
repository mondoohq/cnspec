resource "vercel_project_environment_variables" "app" {
  project_id = "prj_example"
  variables = [
    {
      key       = "RESEND_API_KEY"
      value     = "resend-example"
      target    = ["production", "preview"]
      sensitive = false
    },
  ]
}
