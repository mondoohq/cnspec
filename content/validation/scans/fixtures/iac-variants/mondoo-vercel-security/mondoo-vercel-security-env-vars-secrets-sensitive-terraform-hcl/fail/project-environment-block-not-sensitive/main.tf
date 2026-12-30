resource "vercel_project" "app" {
  name      = "app"
  framework = "nextjs"
  environment = [
    {
      key       = "SUPABASE_SERVICE_ROLE_KEY"
      value     = "service-role-example"
      target    = ["production"]
      sensitive = false
    },
  ]
}
