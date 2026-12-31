resource "aws_vpc_endpoint_service" "example" {
  acceptance_required        = true
  network_load_balancer_arns = ["arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/net/example/0123456789abcdef"]
}

resource "aws_vpc_endpoint_service_allowed_principal" "example" {
  vpc_endpoint_service_id = aws_vpc_endpoint_service.example.id
  principal_arn           = "arn:aws:iam::444455556666:root"
}
