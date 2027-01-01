resource "aws_bedrockagent_flow" "example" {
  name               = "example"
  execution_role_arn = "arn:aws:iam::123456789012:role/example-flow"

  definition {
    node {
      name = "Input"
      type = "Input"

      configuration {
        input {}
      }
    }
  }
}
