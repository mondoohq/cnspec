resource "aws_kms_key" "prompts" {
  description         = "Bedrock prompts"
  enable_key_rotation = true
}

resource "aws_bedrockagent_prompt" "example" {
  name            = "example"
  default_variant = "default"

  customer_encryption_key_arn = aws_kms_key.prompts.arn

  variant {
    name          = "default"
    model_id      = "amazon.nova-lite-v1:0"
    template_type = "TEXT"

    template_configuration {
      text {
        text = "Summarize this text: {{text}}"

        input_variable {
          name = "text"
        }
      }
    }
  }
}
