# The secret has no public prefix, and the prefixed variable is a key designed to be public.
resource "vercel_project_environment_variable" "openai" {
  project_id = "prj_example"
  key        = "OPENAI_API_KEY"
  value      = "sk-example"
  target     = ["production"]
  sensitive  = true
}

resource "vercel_project_environment_variable" "supabase_anon" {
  project_id = "prj_example"
  key        = "NEXT_PUBLIC_SUPABASE_ANON_KEY"
  value      = "anon"
  target     = ["production", "preview", "development"]
  sensitive  = false
}
