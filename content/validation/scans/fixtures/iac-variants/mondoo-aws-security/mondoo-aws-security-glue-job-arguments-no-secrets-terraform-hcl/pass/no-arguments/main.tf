# Compliant: the job has no default arguments.

resource "aws_glue_job" "pass_example" {
  name     = "example"
  role_arn = "arn:aws:iam::111122223333:role/glue"

  command {
    script_location = "s3://example-scripts/job.py"
  }
}
