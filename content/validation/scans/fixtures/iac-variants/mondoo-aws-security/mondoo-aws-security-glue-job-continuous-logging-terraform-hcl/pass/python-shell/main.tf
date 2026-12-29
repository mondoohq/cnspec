resource "aws_glue_job" "example" {
  name         = "example"
  role_arn     = "arn:aws:iam::123456789012:role/example-glue"
  glue_version = "3.0"

  command {
    name            = "pythonshell"
    script_location = "s3://example-scripts/job.py"
  }

  default_arguments = {
    "--job-language" = "python"
  }
}
