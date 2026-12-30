# Non-compliant: user name and password in a secondary source URL.
resource "aws_codebuild_project" "fail_example" {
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
    type     = "BITBUCKET"
    location = "https://bitbucket.org/example/example.git"
  }

  secondary_sources {
    type              = "BITBUCKET"
    source_identifier = "lib"
    location          = "https://app:example@bitbucket.org/example/lib.git"
  }
}
