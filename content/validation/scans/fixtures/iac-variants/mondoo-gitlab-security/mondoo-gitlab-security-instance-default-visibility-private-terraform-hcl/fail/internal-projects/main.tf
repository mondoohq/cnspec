resource "gitlab_application_settings" "this" {
  default_project_visibility = "internal"
  default_group_visibility   = "private"
}
