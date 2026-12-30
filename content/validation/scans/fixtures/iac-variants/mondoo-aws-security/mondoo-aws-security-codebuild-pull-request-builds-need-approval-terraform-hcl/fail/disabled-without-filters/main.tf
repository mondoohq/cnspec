resource "aws_codebuild_webhook" "example" {
  project_name = "example"
  build_type   = "BUILD"

  pull_request_build_policy {
    requires_comment_approval = "DISABLED"
  }
}
