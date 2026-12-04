# Secrets keep unprefixed names; only values meant for the browser carry the public prefix.
resource "vercel_project_environment_variables" "app" {
  project_id = "prj_example"
  variables = [
    {
      key       = "DATABASE_URL"
      value     = "postgres://app:password@db.example.com/app"
      target    = ["production"]
      sensitive = true
    },
    {
      key       = "ANTHROPIC_API_KEY"
      value     = "sk-ant-example"
      target    = ["production"]
      sensitive = true
    },
    {
      key       = "NEXT_PUBLIC_SITE_URL"
      value     = "https://www.example.com"
      target    = ["production", "preview", "development"]
      sensitive = false
    },
  ]
}
