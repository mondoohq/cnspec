resource "aws_athena_workgroup" "example" {
  name = "example"

  configuration {
    enforce_workgroup_configuration    = true
    publish_cloudwatch_metrics_enabled = false

    result_configuration {
      output_location = "s3://example-bucket/results/"

      encryption_configuration {
        encryption_option = "SSE_S3"
      }
    }
  }
}
