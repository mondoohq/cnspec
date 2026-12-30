resource "vercel_project_environment_variable" "database_url" {
  project_id = "prj_example"
  key        = "DATABASE_URL"
  value      = "postgres://app:example@db.example.com:5432/app"
  target     = ["production"]
  sensitive  = false
}
