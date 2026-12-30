resource "aws_glue_job" "example" {
  name         = "example"
  role_arn     = "arn:aws:iam::123456789012:role/example-glue"
  glue_version = "4.0"

  command {
    name            = "glueetl"
    script_location = "s3://example-scripts/job.py"
  }

  default_arguments = {
    "--job-language" = "python"
    "--enable-continuous-cloudwatch-log" = "false"
  }
}
