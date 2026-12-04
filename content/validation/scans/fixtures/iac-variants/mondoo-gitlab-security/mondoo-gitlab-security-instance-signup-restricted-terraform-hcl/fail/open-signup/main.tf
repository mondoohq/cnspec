resource "gitlab_application_settings" "this" {
  signup_enabled                           = true
  require_admin_approval_after_user_signup = false
}
