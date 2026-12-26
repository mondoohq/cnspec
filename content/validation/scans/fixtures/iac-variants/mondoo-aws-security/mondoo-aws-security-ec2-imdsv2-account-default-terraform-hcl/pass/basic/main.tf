# Compliant: new instances require IMDSv2 by default.
resource "aws_ec2_instance_metadata_defaults" "pass_example" {
  http_tokens = "required"
}
