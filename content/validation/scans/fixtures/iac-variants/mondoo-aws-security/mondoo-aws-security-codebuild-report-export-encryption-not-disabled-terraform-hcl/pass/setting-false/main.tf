resource "aws_codebuild_report_group" "example" {
  name = "example"
  type = "TEST"

  export_config {
    type = "S3"

    s3_destination {
      bucket         = "example-reports"
      encryption_key = "arn:aws:kms:us-east-1:123456789012:key/1234abcd-12ab-34cd-56ef-1234567890ab"
      encryption_disabled = false
      packaging      = "NONE"
      path           = "/tests"
    }
  }
}
