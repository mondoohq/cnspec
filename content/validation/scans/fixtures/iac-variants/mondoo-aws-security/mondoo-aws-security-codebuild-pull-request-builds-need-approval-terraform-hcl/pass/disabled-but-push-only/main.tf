resource "aws_codebuild_webhook" "example" {
  project_name = "example"
  build_type   = "BUILD"

  filter_group {
    filter {
      type    = "EVENT"
      pattern = "PUSH"
    }
  }

  pull_request_build_policy {
    requires_comment_approval = "DISABLED"
  }
}
