resource "aws_bedrockagentcore_agent_runtime" "example" {
  agent_runtime_name = "example"
  role_arn           = "arn:aws:iam::123456789012:role/agent-runtime"

  agent_runtime_artifact {
    container_configuration {
      container_uri = "123456789012.dkr.ecr.us-east-1.amazonaws.com/agent:1.0.0"
    }
  }

  network_configuration {
    network_mode = "PUBLIC"
  }
}
