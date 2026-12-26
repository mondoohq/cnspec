# Compliant: the job receives the name of a secret, not its value.

resource "aws_glue_job" "pass_example" {
  name     = "example"
  role_arn = "arn:aws:iam::111122223333:role/glue"

  command {
    script_location = "s3://example-scripts/job.py"
  }

  default_arguments = {
    "--warehouse-secret-name" = "example/warehouse"
    "--job-language" = "python"
  }
}
