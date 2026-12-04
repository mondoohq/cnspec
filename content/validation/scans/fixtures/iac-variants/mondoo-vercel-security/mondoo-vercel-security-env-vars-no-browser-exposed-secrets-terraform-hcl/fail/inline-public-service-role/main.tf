resource "vercel_project" "app" {
  name      = "example-app"
  framework = "nextjs"

  environment = [
    {
      key       = "NEXT_PUBLIC_SUPABASE_SERVICE_ROLE_KEY"
      value     = "service-role"
      target    = ["production"]
      sensitive = true
    },
  ]
}
