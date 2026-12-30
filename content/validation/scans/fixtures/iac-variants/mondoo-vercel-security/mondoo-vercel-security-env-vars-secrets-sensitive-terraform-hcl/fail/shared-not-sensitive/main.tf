resource "vercel_shared_environment_variable" "auth_secret" {
  key         = "NEXTAUTH_SECRET"
  value       = "nextauth-example"
  target      = ["production", "preview"]
  sensitive   = false
  project_ids = ["prj_example"]
}
