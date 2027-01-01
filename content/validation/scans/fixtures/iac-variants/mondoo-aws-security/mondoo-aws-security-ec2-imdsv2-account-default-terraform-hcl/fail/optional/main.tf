# Non-compliant: new instances accept IMDSv1 by default.
resource "aws_ec2_instance_metadata_defaults" "fail_example" {
  http_tokens = "optional"
}
