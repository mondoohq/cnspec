resource "aws_opensearch_domain" "example" {
  domain_name    = "example-domain"
  engine_version = "OpenSearch_2.19"

  identity_center_options {
    enabled_api_access           = true
    identity_center_instance_arn = "arn:aws:sso:::instance/ssoins-1234567890abcdef"
  }

  ebs_options {
    ebs_enabled = true
    volume_type = "gp3"
    volume_size = 100
  }
}
