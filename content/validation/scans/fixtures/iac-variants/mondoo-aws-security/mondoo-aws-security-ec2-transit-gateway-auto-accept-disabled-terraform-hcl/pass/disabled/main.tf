resource "aws_ec2_transit_gateway" "example" {
  description                    = "example"
  auto_accept_shared_attachments = "disable"
}
