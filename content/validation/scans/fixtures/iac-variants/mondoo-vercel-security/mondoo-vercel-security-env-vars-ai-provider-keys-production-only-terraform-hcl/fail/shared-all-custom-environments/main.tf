resource "vercel_shared_environment_variable" "openai" {
  key                              = "OPENAI_API_KEY"
  value                            = "sk-example"
  target                           = ["production"]
  apply_to_all_custom_environments = true
  sensitive                        = true
  project_ids                      = ["prj_example"]
}
