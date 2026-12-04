# The NEXT_PUBLIC_ prefix makes Next.js inline the value into the browser bundle.
resource "vercel_project_environment_variable" "openai" {
  project_id = "prj_example"
  key        = "NEXT_PUBLIC_OPENAI_API_KEY"
  value      = "sk-example"
  target     = ["production"]
  sensitive  = true
}
