resource "aws_codebuild_project" "example" {
  name         = "example"
  service_role = "arn:aws:iam::111122223333:role/example-codebuild"

  artifacts {
    type = "NO_ARTIFACTS"
  }

  environment {
    compute_type = "BUILD_GENERAL1_SMALL"
    image        = "aws/codebuild/amazonlinux-x86_64-standard:5.0"
    type         = "LINUX_CONTAINER"
  }

  source {
    type     = "CODECOMMIT"
    location = "https://git-codecommit.us-east-1.amazonaws.com/v1/repos/example"
  }

  secondary_sources {
    type     = "GITHUB"
    location = "https://github.com/unknown-org/example.git"
    source_identifier = "tools"
  }
}
