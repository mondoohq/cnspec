resource "aws_opensearch_domain" "example" {
  domain_name    = "example-domain"
  engine_version = "OpenSearch_2.19"

  ebs_options {
    ebs_enabled = true
    volume_type = "gp3"
    volume_size = 100
  }
}

resource "aws_opensearch_domain_saml_options" "example" {
  domain_name = aws_opensearch_domain.example.domain_name

  saml_options {
    enabled = false

    idp {
      entity_id        = "https://idp.example.com"
      metadata_content = "<EntityDescriptor/>"
    }
  }
}
