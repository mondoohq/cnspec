resource "aws_cognito_user_pool" "example" {
  name = "example"

  account_recovery_setting {
    recovery_mechanism {
      name     = "admin_only"
      priority = 1
    }
  }
}
