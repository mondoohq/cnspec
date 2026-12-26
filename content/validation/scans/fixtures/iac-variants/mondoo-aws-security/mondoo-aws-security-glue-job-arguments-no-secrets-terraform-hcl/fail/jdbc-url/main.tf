# Non-compliant: a connection URL embeds a user name and password.

resource "aws_glue_job" "fail_example" {
  name     = "example"
  role_arn = "arn:aws:iam::111122223333:role/glue"

  command {
    script_location = "s3://example-scripts/job.py"
  }

  default_arguments = {
    "--source" = "mongodb://app:example@db.example.com:27017/app"
  }
}
