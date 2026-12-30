resource "vercel_project_environment_variable" "stripe_dev" {
  project_id = "prj_example"
  key        = "STRIPE_SECRET_KEY"
  value      = "stripe-test-example"
  target     = ["development"]
  sensitive  = false
}
