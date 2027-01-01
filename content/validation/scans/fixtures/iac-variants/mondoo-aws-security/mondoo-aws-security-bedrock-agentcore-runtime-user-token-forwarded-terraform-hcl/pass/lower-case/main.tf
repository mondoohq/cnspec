resource "aws_bedrockagentcore_agent_runtime" "example" {
  agent_runtime_name = "example"
  role_arn           = "arn:aws:iam::123456789012:role/agent-runtime"

  agent_runtime_artifact {
    container_configuration {
      container_uri = "123456789012.dkr.ecr.us-east-1.amazonaws.com/agent:1.0.0"
    }
  }

  network_configuration {
    network_mode = "VPC"

    network_mode_config {
      subnets         = ["subnet-0123456789abcdef0", "subnet-0123456789abcdef1"]
      security_groups = ["sg-0123456789abcdef0"]
    }
  }

  authorizer_configuration {
    custom_jwt_authorizer {
      discovery_url   = "https://idp.example.com/.well-known/openid-configuration"
      allowed_clients = ["example-client-id"]
    }
  }

  request_header_configuration {
    request_header_allowlist = ["X-Custom-Signature", "authorization"]
  }
}
