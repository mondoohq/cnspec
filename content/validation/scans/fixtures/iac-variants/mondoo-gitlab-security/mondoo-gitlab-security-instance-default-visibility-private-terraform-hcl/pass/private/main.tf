resource "gitlab_application_settings" "this" {
  default_project_visibility = "private"
  default_group_visibility   = "private"
}
