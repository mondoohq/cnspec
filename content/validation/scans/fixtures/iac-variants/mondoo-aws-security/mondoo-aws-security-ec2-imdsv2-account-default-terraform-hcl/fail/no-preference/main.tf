# Non-compliant: the account default names no metadata version.
resource "aws_ec2_instance_metadata_defaults" "fail_example" {
  http_put_response_hop_limit = 1
}
