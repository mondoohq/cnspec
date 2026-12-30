resource "vercel_project_environment_variable" "openai_dev" {
  project_id = "prj_example"
  key        = "OPENAI_API_KEY"
  value      = "sk-dev"
  target     = ["development"]
  sensitive  = false
}
