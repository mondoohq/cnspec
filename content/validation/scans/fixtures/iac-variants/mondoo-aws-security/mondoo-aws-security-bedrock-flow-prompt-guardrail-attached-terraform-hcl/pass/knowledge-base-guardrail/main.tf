resource "aws_bedrockagent_flow" "example" {
  name               = "example"
  execution_role_arn = "arn:aws:iam::123456789012:role/example-flow"

  definition {
    node {
      name = "Answer"
      type = "KnowledgeBase"

      configuration {
        knowledge_base {
          knowledge_base_id = "ABCDEFGHIJ"
          model_id          = "amazon.nova-lite-v1:0"

          guardrail_configuration {
            guardrail_identifier = "a1b2c3d4e5f6"
            guardrail_version    = "1"
          }
        }
      }

      input {
        name       = "retrievalQuery"
        type       = "String"
        expression = "$.data"
      }

      output {
        name = "outputText"
        type = "String"
      }
    }
  }
}
