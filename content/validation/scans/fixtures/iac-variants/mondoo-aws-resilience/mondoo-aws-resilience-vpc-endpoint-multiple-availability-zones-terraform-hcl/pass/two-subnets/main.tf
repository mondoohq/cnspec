resource "aws_vpc_endpoint" "example" {
  vpc_id            = "vpc-0123456789abcdef0"
  service_name      = "com.amazonaws.us-east-1.ssm"
  vpc_endpoint_type = "Interface"
  subnet_ids        = ["subnet-0123456789abcdef0", "subnet-0fedcba9876543210"]
}
