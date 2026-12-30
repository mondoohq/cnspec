resource "vercel_shared_environment_variable" "supabase" {
  key         = "NEXT_PUBLIC_SUPABASE_SERVICE_ROLE_KEY"
  value       = "service-role"
  target      = ["production", "preview"]
  sensitive   = false
  project_ids = ["prj_example"]
}
