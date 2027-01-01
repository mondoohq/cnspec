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

      output {
        name = "document"
        type = "String"
      }
    }

    node {
      name = "Answer"
      type = "Prompt"

      configuration {
        prompt {
          source_configuration {
            resource {
              prompt_arn = "arn:aws:bedrock:eu-central-1:123456789012:prompt/ABCDEFGHIJ"
            }
          }
        }
      }

      input {
        name       = "question"
        type       = "String"
        expression = "$.data"
      }

      output {
        name = "modelCompletion"
        type = "String"
      }
    }
  }
}
