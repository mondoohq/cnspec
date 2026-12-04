resource "gitlab_application_settings" "this" {
  require_two_factor_authentication = true
  two_factor_grace_period           = 48
}
