resource "gitlab_application_settings" "this" {
  allow_local_requests_from_web_hooks_and_services = false
  allow_local_requests_from_system_hooks           = false
}
