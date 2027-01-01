resource "aws_codebuild_webhook" "example" {
  project_name = "example"
  build_type   = "BUILD"

  filter_group {
    filter {
      type    = "EVENT"
      pattern = "PULL_REQUEST_CREATED,PULL_REQUEST_UPDATED"
    }
  }

  pull_request_build_policy {
    requires_comment_approval = "FORK_PULL_REQUESTS"
  }
}
