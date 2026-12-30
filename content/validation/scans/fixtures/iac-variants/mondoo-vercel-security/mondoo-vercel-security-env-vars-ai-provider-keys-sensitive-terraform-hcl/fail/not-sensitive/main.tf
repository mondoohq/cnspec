resource "vercel_project_environment_variable" "anthropic" {
  project_id = "prj_example"
  key        = "ANTHROPIC_API_KEY"
  value      = "sk-ant-example"
  target     = ["production"]
  sensitive  = false
}
