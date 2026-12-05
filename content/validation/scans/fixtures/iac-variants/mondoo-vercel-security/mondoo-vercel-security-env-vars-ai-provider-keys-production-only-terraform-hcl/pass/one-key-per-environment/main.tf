resource "vercel_project_environment_variable" "openai_production" {
  project_id = "prj_example"
  key        = "OPENAI_API_KEY"
  value      = "sk-production"
  target     = ["production"]
  sensitive  = true
}

resource "vercel_project_environment_variable" "openai_preview" {
  project_id = "prj_example"
  key        = "OPENAI_API_KEY"
  value      = "sk-preview"
  target     = ["preview"]
  sensitive  = true
}
