# Non-compliant: a database password is passed as a job parameter.

resource "aws_glue_job" "fail_example" {
  name     = "example"
  role_arn = "arn:aws:iam::111122223333:role/glue"

  command {
    script_location = "s3://example-scripts/job.py"
  }

  default_arguments = {
    "--db-password" = "correct-horse-battery"
  }
}
