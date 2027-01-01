resource "aws_cognito_user_pool" "example" {
  name = "example"

  account_recovery_setting {
    recovery_mechanism {
      name     = "verified_email"
      priority = 1
    }
  }
}
