resource "vercel_project_environment_variable" "database_url" {
  project_id = "prj_example"
  key        = "DATABASE_URL"
  value      = "postgres://app:example@db.example.com:5432/app"
  target     = ["production", "preview"]
  sensitive  = true
}

# Project variables can be sensitive in Development too.
resource "vercel_project_environment_variable" "stripe_dev" {
  project_id = "prj_example"
  key        = "STRIPE_SECRET_KEY"
  value      = "stripe-test-example"
  target     = ["development"]
  sensitive  = true
}

resource "vercel_project_environment_variables" "app" {
  project_id = "prj_example"
  variables = [
    {
      key       = "RESEND_API_KEY"
      value     = "resend-example"
      target    = ["production"]
      sensitive = true
    },
    {
      # Not a credential.
      key       = "APP_NAME"
      value     = "example"
      target    = ["production"]
      sensitive = false
    },
    {
      # Browser-prefixed: compiled into public JavaScript whatever its type.
      key       = "NEXT_PUBLIC_MAPBOX_TOKEN"
      value     = "mapbox-public-example"
      target    = ["production"]
      sensitive = false
    },
  ]
}

# The provider refuses sensitive = true on a shared variable that targets development.
resource "vercel_shared_environment_variable" "auth_secret_dev" {
  key         = "NEXTAUTH_SECRET"
  value       = "nextauth-dev"
  target      = ["development"]
  sensitive   = false
  project_ids = ["prj_example"]
}
