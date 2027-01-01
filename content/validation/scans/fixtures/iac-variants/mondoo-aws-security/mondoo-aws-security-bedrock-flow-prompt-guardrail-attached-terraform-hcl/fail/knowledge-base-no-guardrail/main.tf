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
