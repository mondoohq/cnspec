resource "vercel_project_environment_variable" "anthropic" {
  project_id = "prj_example"
  key        = "ANTHROPIC_API_KEY"
  value      = "sk-ant-example"
  target     = ["production", "preview"]
  sensitive  = true
}

# Development cannot use the sensitive type, so a development-only key is out of scope.
resource "vercel_project_environment_variable" "anthropic_dev" {
  project_id = "prj_example"
  key        = "ANTHROPIC_API_KEY"
  value      = "sk-ant-dev"
  target     = ["development"]
  sensitive  = false
}
