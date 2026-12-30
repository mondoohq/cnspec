# The VITE_ prefix makes Vite embed the value in the client bundle.
resource "vercel_project_environment_variables" "app" {
  project_id = "prj_example"
  variables = [
    {
      key       = "VITE_API_BASE_URL"
      value     = "https://api.example.com"
      target    = ["production", "preview"]
      sensitive = false
    },
    {
      key       = "VITE_DATABASE_URL"
      value     = "postgres://app:password@db.example.com/app"
      target    = ["production"]
      sensitive = true
    },
  ]
}
