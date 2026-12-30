resource "aws_vpc_endpoint_service" "example" {
  acceptance_required        = true
  network_load_balancer_arns = ["arn:aws:elasticloadbalancing:us-east-1:123456789012:loadbalancer/net/example/0123456789abcdef"]
  allowed_principals         = ["arn:aws:iam::444455556666:root"]
}
