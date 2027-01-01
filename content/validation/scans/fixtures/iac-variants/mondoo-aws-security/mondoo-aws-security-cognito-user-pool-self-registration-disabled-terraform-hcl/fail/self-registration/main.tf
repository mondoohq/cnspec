resource "aws_cognito_user_pool" "example" {
  name = "example"

  admin_create_user_config {
    allow_admin_create_user_only = false
  }
}
