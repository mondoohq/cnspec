resource "aws_codebuild_webhook" "example" {
  project_name = "example"
  build_type   = "BUILD"

  filter_group {
    filter {
      type    = "EVENT"
      pattern = "PULL_REQUEST_CREATED,PULL_REQUEST_UPDATED"
    }
    filter {
      type    = "ACTOR_ACCOUNT_ID"
      pattern = "^1234567$"
    }
    filter {
      type    = "BASE_REF"
      pattern = "refs/heads/dev"
      exclude_matched_pattern = true
    }
  }
}
