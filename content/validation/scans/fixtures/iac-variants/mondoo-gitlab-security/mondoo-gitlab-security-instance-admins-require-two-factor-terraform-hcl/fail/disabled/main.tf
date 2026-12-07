resource "gitlab_application_settings" "this" {
  require_admin_two_factor_authentication = false
}
