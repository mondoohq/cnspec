resource "vercel_project_environment_variable" "anthropic" {
  project_id = "prj_example"
  key        = "ANTHROPIC_API_KEY"
  value      = "sk-ant-example"
  target     = ["production", "preview"]
  sensitive  = true
}

# Project variables can be sensitive in Development too.
resource "vercel_project_environment_variable" "anthropic_dev" {
  project_id = "prj_example"
  key        = "ANTHROPIC_API_KEY"
  value      = "sk-ant-dev"
  target     = ["development"]
  sensitive  = true
}

resource "vercel_project_environment_variables" "app" {
  project_id = "prj_example"
  variables = [
    {
      key       = "GEMINI_API_KEY"
      value     = "gemini-example"
      target    = ["production"]
      sensitive = true
    },
    {
      key       = "NEXT_PUBLIC_SITE_URL"
      value     = "https://www.example.com"
      target    = ["production"]
      sensitive = false
    },
  ]
}

# The provider refuses sensitive = true on a shared variable that targets development.
resource "vercel_shared_environment_variable" "openai_dev" {
  key         = "OPENAI_API_KEY"
  value       = "sk-dev"
  target      = ["development"]
  sensitive   = false
  project_ids = ["prj_example"]
}
