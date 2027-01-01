resource "aws_cognito_user_pool" "example" {
  name = "example"

  password_policy {
    minimum_length = 14
  }
}
